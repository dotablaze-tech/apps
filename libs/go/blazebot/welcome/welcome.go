// Package welcome greets new members and gives them the configured roles.
//
// A member who leaves and rejoins is welcomed and granted again: a record only
// counts when it is no older than the member's current joined_at. Nothing is
// cleared on GUILD_MEMBER_REMOVE, so a leave the bot was offline for cannot be
// missed.
package welcome

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
	"libs/go/blazebot/config"
)

// CatchUpLimit is the most members given roles by catch-up in one guild load.
// The rest are picked up by a later one.
const CatchUpLimit = 100

// CatchUpWindow bounds catch-up to recent joins. Older members without the
// role either predate auto-roles or had it removed by a moderator, and
// neither should be changed by a bot restart.
const CatchUpWindow = 7 * 24 * time.Hour

const defaultTemplate = "Hey {user}, welcome to {server}!"

const (
	bannerName  = "banner-welcome.jpg"
	bannerColor = 0x5CE1E6
)

//go:embed assets/banner-welcome.jpg
var banner []byte

type guildConfig struct {
	// ChannelID is where the welcome is posted; empty means no welcome.
	ChannelID string `json:"channel_id"`
	// Template may use {user} and {server}.
	Template    string   `json:"template"`
	AutoRoleIDs []string `json:"auto_role_ids"`
	// ServerName stands in for {server} when the guild is not cached.
	ServerName string `json:"server_name"`
}

type module struct {
	d     bot.Deps
	store Store
	// cfgs holds each configured guild's settings, decoded once by Init.
	cfgs map[string]guildConfig

	// mu keeps catch-up sequential and guards attempts.
	mu sync.Mutex
	// attempts counts catch-up grants since each guild last loaded.
	attempts map[string]int

	// refused holds the memberships Discord refused every owed role for. Only
	// catch-up retries them, not each nickname or role edit.
	refused sync.Map
}

type membership struct {
	guildID, userID string
	joined          int64
}

func membershipOf(m discordgo.Member) membership {
	return membership{m.GuildID, m.User.ID, m.JoinedAt.UnixNano()}
}

// Option changes how the module is built.
type Option func(*module)

// WithStore replaces the database-backed store.
func WithStore(s Store) Option { return func(m *module) { m.store = s } }

// New returns the welcome module.
func New(opts ...Option) bot.Module {
	m := &module{attempts: map[string]int{}}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (*module) Name() string { return "welcome" }

func (w *module) Init(r *bot.Router, d bot.Deps) error {
	w.d = d
	if w.store == nil {
		if d.DB == nil {
			return errors.New("a database is required")
		}
		w.store = NewSQLStore(d.DB)
	}
	w.cfgs = map[string]guildConfig{}
	for _, id := range d.Guilds.IDs() {
		if id == "" || !d.Cfg.GuildAllowed(id) {
			continue
		}
		cfg := guildConfig{Template: defaultTemplate}
		ok, err := d.Guilds.Section(id, "welcome", &cfg)
		if err != nil {
			d.Log.Error("guild config", "error", err)
		}
		if ok {
			w.cfgs[id] = cfg
		}
	}
	bot.On(r, w.onJoin)
	bot.On(r, w.onUpdate)
	bot.On(r, w.onGuildCreate)
	bot.On(r, w.onMembersChunk)
	// Listed rather than "not production", so an unset mode fails closed.
	if d.Cfg.Mode == config.ModeNon || d.Cfg.Mode == config.ModeLocal {
		permissions := int64(discordgo.PermissionManageGuild)
		r.Command(&discordgo.ApplicationCommand{
			Name:                     "simulate-join",
			Description:              "Test only: run the welcome and auto-roles as if you had just joined",
			DefaultMemberPermissions: &permissions,
		}, w.simulateJoin)
	}
	return nil
}

func (w *module) config(guildID string) (guildConfig, bool) {
	cfg, ok := w.cfgs[guildID]
	return cfg, ok
}

// snapshot copies a member that the state cache may be rewriting.
func (w *module) snapshot(m *discordgo.Member) discordgo.Member {
	w.d.State.RLock()
	defer w.d.State.RUnlock()
	return *m
}

func human(m *discordgo.Member) bool { return m != nil && m.User != nil && !m.User.Bot }

func (w *module) onJoin(ctx context.Context, e *discordgo.GuildMemberAdd) {
	if !human(e.Member) {
		return
	}
	cfg, ok := w.config(e.GuildID)
	if !ok {
		return
	}
	m := w.snapshot(e.Member)
	w.greet(ctx, cfg, m)
	if !m.Pending {
		w.grant(ctx, cfg, m)
	}
}

func (w *module) onUpdate(ctx context.Context, e *discordgo.GuildMemberUpdate) {
	if !human(e.Member) {
		return
	}
	cfg, ok := w.config(e.GuildID)
	if !ok || len(cfg.AutoRoleIDs) == 0 {
		return
	}
	m := w.snapshot(e.Member)
	if m.Pending {
		return
	}
	// Updates also fire for nickname and role edits, including a moderator
	// removing an auto-role. Act only on a member who just passed screening or
	// whose recent join the bot welcomed in this membership; a record from an
	// earlier membership, or from before auto-roles were configured, would
	// otherwise re-add roles someone took away.
	if e.BeforeUpdate == nil || !e.BeforeUpdate.Pending {
		r, found, err := w.store.Get(ctx, m.GuildID, m.User.ID)
		if err != nil {
			w.d.Log.Error("read member record", "guild", m.GuildID, "user", m.User.ID, "error", err)
		}
		if !found || r.WelcomedAt.Before(m.JoinedAt) || w.d.Now().Sub(m.JoinedAt) > CatchUpWindow {
			return
		}
		if _, ok := w.refused.Load(membershipOf(m)); ok {
			return
		}
	}
	w.grant(ctx, cfg, m)
}

type greeting int

const (
	greetingOff greeting = iota
	greetingPosted
	greetingRepeated
	greetingFailed
)

func (w *module) greet(ctx context.Context, cfg guildConfig, m discordgo.Member) greeting {
	if cfg.ChannelID == "" {
		return greetingOff
	}
	log := w.d.Log.With("guild", m.GuildID, "user", m.User.ID)
	// Claimed before posting: a lost welcome is better than a double one.
	claimed, err := w.store.ClaimWelcome(ctx, m.GuildID, m.User.ID, m.JoinedAt, w.stamp(m))
	if err != nil {
		log.Error("record welcome", "error", err)
		return greetingFailed
	}
	if !claimed {
		return greetingRepeated
	}
	content := strings.NewReplacer(
		"{user}", "<@"+m.User.ID+">",
		"{server}", w.serverName(cfg, m.GuildID),
	).Replace(cfg.Template)
	if err := w.post(ctx, cfg.ChannelID, content, m.User.ID); err != nil {
		log.Error("post welcome", "channel", cfg.ChannelID, "error", err)
		// Only a refusal proves nothing was posted; after a timeout or 5xx the
		// message may exist, and a repeated join event would post it twice.
		if permanent(err) {
			if err := w.store.ReleaseWelcome(context.WithoutCancel(ctx), m.GuildID, m.User.ID); err != nil {
				log.Error("release welcome", "error", err)
			}
		}
		return greetingFailed
	}
	return greetingPosted
}

// post sends the welcome with the banner. A refusal, such as a missing Attach
// Files permission, is retried as text so the art never costs the welcome. Any
// other failure is not: the first send may have gone through.
func (w *module) post(ctx context.Context, channelID, content, userID string) error {
	msg := discordgo.MessageSend{
		Content: content,
		AllowedMentions: &discordgo.MessageAllowedMentions{
			Parse: []discordgo.AllowedMentionType{},
			Users: []string{userID},
		},
	}
	art := msg
	art.Embeds = []*discordgo.MessageEmbed{{
		Color: bannerColor,
		Image: &discordgo.MessageEmbedImage{URL: "attachment://" + bannerName},
	}}
	art.Files = []*discordgo.File{{Name: bannerName, ContentType: "image/jpeg", Reader: bytes.NewReader(banner)}}
	_, err := w.d.Discord.ChannelMessageSendComplex(channelID, &art, discordgo.WithContext(ctx))
	if err == nil || !permanent(err) {
		return err
	}
	w.d.Log.Warn("post welcome without banner", "channel", channelID, "error", err)
	_, err = w.d.Discord.ChannelMessageSendComplex(channelID, &msg, discordgo.WithContext(ctx))
	return err
}

func (w *module) serverName(cfg guildConfig, guildID string) string {
	if g, err := w.d.State.Guild(guildID); err == nil {
		w.d.State.RLock()
		defer w.d.State.RUnlock()
		if g.Name != "" {
			return g.Name
		}
	}
	if cfg.ServerName != "" {
		return cfg.ServerName
	}
	return "the server"
}

// stamp is the time to record for m. It is never before the join, so that
// Discord's clock running ahead of ours cannot make a record look stale.
func (w *module) stamp(m discordgo.Member) time.Time {
	if now := w.d.Now(); now.After(m.JoinedAt) {
		return now
	}
	return m.JoinedAt
}

// granted reports whether r shows a grant during m's current membership.
func granted(r Record, m discordgo.Member) bool {
	return !r.RolesGrantedAt.IsZero() && !r.RolesGrantedAt.Before(m.JoinedAt)
}

func missingRoles(cfg guildConfig, m discordgo.Member) (missing, had []string) {
	for _, id := range cfg.AutoRoleIDs {
		if slices.Contains(m.Roles, id) {
			had = append(had, id)
		} else {
			missing = append(missing, id)
		}
	}
	return missing, had
}

type grantResult struct {
	added, had, failed []string
}

// grant adds the auto-roles m lacks, once per membership. A transient failure
// leaves the grant unrecorded so a later update or catch-up retries it. A
// refusal (missing permission, role above the bot's) does so only when m got or
// held none of the auto-roles, and then catch-up alone retries it. Otherwise,
// as when a role is gone, the grant is recorded: retrying would put back the
// other roles, undoing a moderator who removed them.
func (w *module) grant(ctx context.Context, cfg guildConfig, m discordgo.Member) (res grantResult) {
	if len(cfg.AutoRoleIDs) == 0 {
		return res
	}
	log := w.d.Log.With("guild", m.GuildID, "user", m.User.ID)
	record, _, err := w.store.Get(ctx, m.GuildID, m.User.ID)
	if err != nil {
		log.Error("read member record", "error", err)
		res.failed = cfg.AutoRoleIDs
		return res
	}
	if granted(record, m) {
		return res
	}
	missing, had := missingRoles(cfg, m)
	res.had = had
	retry, refused := false, false
	for _, role := range missing {
		if err := w.d.Discord.GuildMemberRoleAdd(m.GuildID, m.User.ID, role, discordgo.WithContext(ctx)); err != nil {
			log.Error("add auto-role", "role", role, "error", err)
			res.failed = append(res.failed, role)
			refused = refused || forbidden(err)
			retry = retry || !permanent(err)
			continue
		}
		log.Info("added auto-role", "role", role)
		res.added = append(res.added, role)
	}
	if refused && len(res.added)+len(res.had) == 0 {
		w.refused.Store(membershipOf(m), struct{}{})
		retry = true
	}
	if !retry {
		w.markGranted(ctx, m)
	}
	return res
}

// forbidden reports a refusal that someone can lift by fixing the bot's
// permissions or role position.
func forbidden(err error) bool {
	var rest *discordgo.RESTError
	return errors.As(err, &rest) && rest.Response != nil && rest.Response.StatusCode == 403
}

// permanent reports whether Discord refused for a reason a retry cannot fix.
func permanent(err error) bool {
	var rest *discordgo.RESTError
	if !errors.As(err, &rest) || rest.Response == nil {
		return false
	}
	switch rest.Response.StatusCode {
	case 400, 403, 404:
		return true
	}
	return false
}

func (w *module) markGranted(ctx context.Context, m discordgo.Member) {
	// The roles are already added; a shutdown cancelling ctx must not lose the mark.
	if err := w.store.MarkRolesGranted(context.WithoutCancel(ctx), m.GuildID, m.User.ID, w.stamp(m)); err != nil {
		w.d.Log.Error("record role grant", "guild", m.GuildID, "user", m.User.ID, "error", err)
	}
}

func (w *module) onGuildCreate(ctx context.Context, e *discordgo.GuildCreate) {
	if e.Guild == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.attempts, e.ID)
	g, err := w.d.State.Guild(e.ID)
	if err != nil {
		return
	}
	w.catchUp(ctx, e.ID, w.snapshotAll(e.ID, func() []*discordgo.Member { return g.Members }))
}

// Large guilds deliver most members in chunks after GuildCreate.
func (w *module) onMembersChunk(ctx context.Context, e *discordgo.GuildMembersChunk) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.catchUp(ctx, e.GuildID, w.snapshotAll(e.GuildID, func() []*discordgo.Member { return e.Members }))
}

// snapshotAll copies members that the state cache may be rewriting. The list is
// fetched through a func so that it is also read under the lock.
func (w *module) snapshotAll(guildID string, list func() []*discordgo.Member) []discordgo.Member {
	w.d.State.RLock()
	defer w.d.State.RUnlock()
	members := list()
	out := make([]discordgo.Member, 0, len(members))
	for _, m := range members {
		c := *m
		c.GuildID = guildID
		out = append(out, c)
	}
	return out
}

// catchUp grants the roles owed to members who joined or passed screening
// while the bot was away. Members who already hold them are recorded too, so a
// moderator removing a role later is not undone by the next restart. The
// caller holds w.mu.
func (w *module) catchUp(ctx context.Context, guildID string, members []discordgo.Member) {
	if !w.d.Cfg.GuildAllowed(guildID) {
		return
	}
	cfg, ok := w.config(guildID)
	if !ok || len(cfg.AutoRoleIDs) == 0 {
		return
	}
	before, deferred := w.attempts[guildID], 0
	for _, m := range members {
		if ctx.Err() != nil {
			return
		}
		if !human(&m) || m.Pending {
			continue
		}
		if m.JoinedAt.IsZero() || w.d.Now().Sub(m.JoinedAt) > CatchUpWindow {
			continue
		}
		record, _, err := w.store.Get(ctx, m.GuildID, m.User.ID)
		if err != nil {
			// The database is the likely culprit, so the rest would fail too.
			w.d.Log.Error("auto-role catch-up stopped", "guild", guildID, "error", err)
			return
		}
		if granted(record, m) {
			continue
		}
		if missing, _ := missingRoles(cfg, m); len(missing) == 0 {
			w.markGranted(ctx, m)
			continue
		}
		if w.attempts[guildID] >= CatchUpLimit {
			deferred++
			continue
		}
		w.attempts[guildID]++
		w.grant(ctx, cfg, m)
	}
	if n := w.attempts[guildID] - before; n > 0 || deferred > 0 {
		w.d.Log.Info("auto-role catch-up", "guild", guildID, "members", n, "deferred", deferred)
	}
}

func (w *module) simulateJoin(ctx context.Context, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand || i.Member == nil || i.Member.User == nil {
		return
	}
	// The pipeline can outlast the three seconds Discord allows for a reply.
	err := w.d.Discord.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}, discordgo.WithContext(ctx))
	if err != nil {
		w.d.Log.Error("defer /simulate-join", "error", err)
		return
	}
	m := *i.Member
	m.GuildID = i.GuildID
	report := w.simulate(ctx, m)
	_, err = w.d.Discord.InteractionResponseEdit(i.Interaction,
		&discordgo.WebhookEdit{Content: &report}, discordgo.WithContext(ctx))
	if err != nil {
		w.d.Log.Error("reply to /simulate-join", "error", err)
	}
}

func (w *module) simulate(ctx context.Context, m discordgo.Member) string {
	cfg, ok := w.config(m.GuildID)
	if !ok {
		return "Welcome is not configured for this server."
	}
	// Forgetting the member makes every run behave like a first join.
	if err := w.store.Delete(ctx, m.GuildID, m.User.ID); err != nil {
		w.d.Log.Error("reset member record", "guild", m.GuildID, "user", m.User.ID, "error", err)
		return "Could not reset your record; see the bot logs."
	}
	lines := []string{"Simulated your join:"}
	switch w.greet(ctx, cfg, m) {
	case greetingOff:
		lines = append(lines, "- No welcome channel configured.")
	case greetingPosted:
		lines = append(lines, "- Welcome message posted in <#"+cfg.ChannelID+">.")
	case greetingRepeated:
		lines = append(lines, "- Welcome message already posted.")
	case greetingFailed:
		lines = append(lines, "- Welcome message failed; see the bot logs.")
	}
	switch {
	case len(cfg.AutoRoleIDs) == 0:
		lines = append(lines, "- No auto-roles configured.")
	case m.Pending:
		lines = append(lines, "- Auto-roles wait until you pass the rules screening.")
	default:
		res := w.grant(ctx, cfg, m)
		for _, part := range []struct {
			label string
			roles []string
		}{{"Added", res.added}, {"Already had", res.had}, {"Failed to add", res.failed}} {
			if len(part.roles) > 0 {
				lines = append(lines, "- "+part.label+": <@&"+strings.Join(part.roles, ">, <@&")+">")
			}
		}
	}
	return strings.Join(lines, "\n")
}
