package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

type rig struct {
	*testing.T
	f     *fakeTwitch
	b     *bot
	log   *syncBuffer
	clock time.Time
}

func newRig(t *testing.T, cfg settings) *rig {
	f := newFake(t)
	log, out := testLog(t)
	r := &rig{T: t, f: f, log: out, clock: time.Unix(10_000, 0)}
	r.b = newBot(cfg, f.client(log), log)
	// Pacing has its own tests.
	r.b.replies = outbox{window: replyWindow, most: 1000}
	r.b.now = func() time.Time { return r.clock }
	r.b.cooldown.now = r.b.now
	return r
}

func everyone(t *testing.T) *rig { return newRig(t, config("!clip")) }

// send handles a message and returns the replies it caused.
func (r *rig) send(ev chatEvent) []string {
	return r.sendAt(r.clock, ev)
}

func (r *rig) sendAt(sentAt time.Time, ev chatEvent) []string {
	r.b.handle(context.Background(), sentAt, ev)
	r.b.pending.Wait()
	var replies []string
	for len(r.f.sent) > 0 {
		replies = append(replies, (<-r.f.sent)["message"])
	}
	return replies
}

// clips reports whether a fresh request, well past every cooldown, makes one.
func (r *rig) clips(ev chatEvent) bool {
	r.clock = r.clock.Add(time.Hour)
	before := r.f.createCalls.Load()
	r.send(ev)
	return r.f.createCalls.Load() > before
}

func TestCommandMatchesTheFirstWholeWord(t *testing.T) {
	r := everyone(t)
	for _, text := range []string{"!clip", "!CLIP", "  !Clip that was great", "!clip \U000E0000"} {
		if !r.clips(event("7", "v", text)) {
			t.Errorf("%q ignored", text)
		}
	}
	for _, text := range []string{"", "clip", "!cliptest", "!clips", "!clip!", "hey !clip", "@someone !clip"} {
		if r.clips(event("7", "v", text)) {
			t.Errorf("%q made a clip", text)
		}
	}
}

func TestTestAndProductionCommandsNeverOverlap(t *testing.T) {
	for command, other := range map[string]string{"!clip": "!cliptest", "!cliptest": "!clip"} {
		r := newRig(t, config(command))
		for _, text := range []string{other, other + " off", strings.ToUpper(other)} {
			if r.clips(event(broadcaster, "owner", text)) || r.b.off.Load() {
				t.Errorf("%s bot acted on %q", command, text)
			}
		}
		if !r.clips(event(broadcaster, "owner", command)) {
			t.Errorf("%s bot ignored its own command", command)
		}
	}
}

func TestOldMessagesAreIgnored(t *testing.T) {
	r := everyone(t)
	if got := r.sendAt(r.clock.Add(-31*time.Second), event("7", "v", "!clip")); got != nil {
		t.Errorf("old message answered: %v", got)
	}
	if got := r.sendAt(time.Time{}, event("7", "v", "!clip")); got != nil {
		t.Errorf("message without a time answered: %v", got)
	}
	if got := r.sendAt(r.clock.Add(-29*time.Second), event("7", "v", "!clip")); len(got) != 1 {
		t.Errorf("recent message ignored: %v", got)
	}
}

func TestRepeatedMessagesAreIgnored(t *testing.T) {
	r := everyone(t)
	ev := event("7", "v", "!clip")
	if !r.clips(ev) {
		t.Fatal("first delivery ignored")
	}
	if r.clips(ev) {
		t.Error("second delivery made a clip")
	}
	ev.MessageID = ""
	if r.clips(ev) {
		t.Error("message without an id made a clip")
	}
}

func TestRememberedIDsAreBounded(t *testing.T) {
	ids := newRecentIDs(2)
	for _, id := range []string{"a", "b", "c"} {
		if !ids.add(id) {
			t.Fatalf("%s reported as seen", id)
		}
	}
	if ids.add("c") || ids.add("b") {
		t.Error("forgot a recent id")
	}
	if len(ids.ids) != 2 || !ids.add("a") {
		t.Errorf("not bounded: %d", len(ids.ids))
	}
}

func TestSharedChatFromAnotherChannelIsIgnored(t *testing.T) {
	r := everyone(t)
	ev := event("7", "v", "!clip")
	ev.SourceBroadcasterID = "999"
	if r.clips(ev) {
		t.Error("other channel's command made a clip")
	}
	ev = event("7", "v", "!clip off", "moderator")
	ev.SourceBroadcasterID = "999"
	r.send(ev)
	if r.b.off.Load() {
		t.Error("other channel's moderator turned clipping off")
	}
	ev = event("7", "v", "!clip")
	ev.SourceBroadcasterID = broadcaster
	if !r.clips(ev) {
		t.Error("own channel's command ignored during shared chat")
	}
}

func TestTheBotAccountIsIgnored(t *testing.T) {
	r := everyone(t)
	for _, badges := range [][]string{nil, {"moderator"}, {"broadcaster"}} {
		for _, text := range []string{"!clip", "!clip off"} {
			got := r.send(event(botID, "bot", text, badges...))
			if got != nil || r.b.off.Load() || r.f.createCalls.Load() != 0 {
				t.Errorf("%q with %v: replies %v, off %v", text, badges, got, r.b.off.Load())
			}
		}
	}
	r.b.off.Store(true)
	r.send(event(botID, "bot", "!clip on", "moderator"))
	if !r.b.off.Load() {
		t.Error("bot account turned clipping on")
	}
	r.b.off.Store(false)
	// None of it used up the channel's cooldown.
	if got := r.send(event("7", "v", "!clip")); len(got) != 1 {
		t.Errorf("got %v", got)
	}
}

func TestOwnerRightsBelongToTheChannelOwner(t *testing.T) {
	cfg := config("!clip")
	cfg.broadcasterOnly = true
	r := newRig(t, cfg)
	if got := r.send(event(broadcaster, "owner", "!clip off")); len(got) != 1 || !r.b.off.Load() {
		t.Errorf("owner could not turn clipping off: %v", got)
	}
	if got := r.send(event(broadcaster, "owner", "!clip on")); len(got) != 1 || r.b.off.Load() {
		t.Errorf("owner could not turn clipping on: %v", got)
	}
}

func TestOnlyAChangeIsConfirmed(t *testing.T) {
	r := everyone(t)
	mod := func(text string) []string { return r.send(event("8", "m", text, "moderator")) }
	if got := mod("!clip on"); got != nil {
		t.Errorf("confirmed a no-op: %v", got)
	}
	if got := mod("!clip off"); len(got) != 1 {
		t.Errorf("change not confirmed: %v", got)
	}
	if got := mod("!clip off"); got != nil || !r.b.off.Load() {
		t.Errorf("confirmed a no-op: %v", got)
	}
}

func TestRepliesStayInsideTheChatLimits(t *testing.T) {
	r := everyone(t)
	r.b.replies = outbox{window: replyWindow, most: replyMost}
	sent := 0
	for range 10 {
		sent += len(r.send(event("8", "m", "!clip off", "moderator")))
		sent += len(r.send(event("8", "m", "!clip on", "moderator")))
	}
	if sent != 4 {
		t.Errorf("sent %d confirmations in one window, want 4", sent)
	}
	// Skipping the confirmation must not skip the command.
	r.send(event("8", "m", "!clip off", "moderator"))
	if !r.b.off.Load() || !strings.Contains(r.log.String(), "reply budget") {
		t.Errorf("off %v, log %s", r.b.off.Load(), r.log)
	}
	r.clock = r.clock.Add(30 * time.Second)
	if got := r.send(event("8", "m", "!clip on", "moderator")); len(got) != 1 {
		t.Errorf("budget never came back: %v", got)
	}
}

func TestReplySlotsAreSpacedApart(t *testing.T) {
	o := &newBot(config("!clip"), nil, nil).replies
	now := time.Unix(1000, 0)
	for i, want := range []time.Duration{0, 2 * time.Second, 4 * time.Second, 6 * time.Second} {
		if wait, ok := o.reserve(now); !ok || wait != want {
			t.Errorf("reply %d: wait %s %v, want %s", i, wait, ok, want)
		}
	}
	if _, ok := o.reserve(now.Add(29 * time.Second)); ok {
		t.Error("fifth reply within 30s allowed")
	}
	if wait, ok := o.reserve(now.Add(30 * time.Second)); !ok || wait != 0 {
		t.Errorf("after the window: %s %v", wait, ok)
	}
}

func TestRefusedClipGetsANeutralReply(t *testing.T) {
	r := everyone(t)
	r.f.createStatus = http.StatusForbidden
	r.f.errorMessage = "User is banned rt-SECRET cs-SECRET at-SECRET"
	got := r.send(event("7", "v", "!clip"))
	if len(got) != 1 || got[0] != "Can't clip: this channel's clip settings don't allow it." {
		t.Errorf("got %v", got)
	}
	for _, want := range []string{"status 403", "User is banned"} {
		if !strings.Contains(r.log.String(), want) {
			t.Errorf("log lacks %q: %s", want, r.log)
		}
	}
}

func TestBroadcasterOnly(t *testing.T) {
	cfg := config("!clip")
	cfg.broadcasterOnly = true
	r := newRig(t, cfg)
	if r.clips(event("7", "v", "!clip", "broadcaster", "moderator")) {
		t.Error("viewer made a clip")
	}
	if r.clips(event(botID, "bot", "!clip", "moderator")) {
		t.Error("bot account made a clip")
	}
	if !r.clips(event(broadcaster, "owner", "!clip")) {
		t.Error("broadcaster ignored")
	}
}

func TestCooldowns(t *testing.T) {
	r := everyone(t)
	step := func(after time.Duration, user string, want bool) {
		t.Helper()
		r.clock = r.clock.Add(after)
		got := r.send(event(user, "v"+user, "!clip"))
		if (len(got) == 1) != want || len(got) > 1 {
			t.Errorf("viewer %s after %s: replies %v, want a clip: %v", user, after, got, want)
		}
	}
	step(0, "1", true)
	step(29*time.Second, "2", false) // channel cooldown, silent
	step(time.Second, "2", true)     // channel free 30s after viewer 1
	step(29*time.Second, "3", false) // the channel cooldown restarted
	// The channel is free again, so only viewer 2's own minute can refuse.
	step(30*time.Second, "2", false)
	step(time.Second, "2", true) // 60s after viewer 2's clip
}

func TestOfflineReplyUsesTheCooldown(t *testing.T) {
	r := everyone(t)
	r.f.createStatus = http.StatusNotFound
	if got := r.send(event("1", "a", "!clip")); len(got) != 1 || got[0] != "Can't clip: the stream is offline." {
		t.Fatalf("got %v", got)
	}
	r.clock = r.clock.Add(29 * time.Second)
	if got := r.send(event("2", "b", "!clip")); got != nil {
		t.Errorf("offline reply repeated within the cooldown: %v", got)
	}
}

func TestOneClipAtATime(t *testing.T) {
	r := everyone(t)
	r.b.busy.Store(true)
	if r.clips(event("1", "a", "!clip")) {
		t.Error("second clip started while one was running")
	}
	r.b.busy.Store(false)
	// The refused request did not use up anyone's cooldown.
	if got := r.send(event("1", "a", "!clip")); len(got) != 1 {
		t.Errorf("got %v", got)
	}
}

func TestOnOffPermissions(t *testing.T) {
	r := everyone(t)
	for name, ev := range map[string]chatEvent{
		"viewer":     event("7", "v", "!clip off"),
		"vip":        event("7", "v", "!clip off", "vip", "subscriber"),
		"fake badge": event("7", "v", "!clip off", "broadcaster"),
	} {
		if got := r.send(ev); got != nil || r.b.off.Load() || r.f.createCalls.Load() != 0 {
			t.Errorf("%s: replies %v, off %v", name, got, r.b.off.Load())
		}
	}
	for name, who := range map[string]chatEvent{
		"broadcaster":    event(broadcaster, "owner", "!clip OFF"),
		"moderator":      event("8", "m", "!clip off", "subscriber", "moderator"),
		"lead moderator": event("9", "l", "!clip off", "lead_moderator"),
	} {
		if got := r.send(who); len(got) != 1 || got[0] != "Clipping is off." || !r.b.off.Load() {
			t.Errorf("%s: replies %v, off %v", name, got, r.b.off.Load())
		}
		if r.clips(event("7", "v", "!clip")) || r.clips(event(broadcaster, "owner", "!clip")) {
			t.Errorf("%s: clipped while off", name)
		}
		on := who
		on.MessageID += "-on"
		on.Message.Text = "!clip on"
		if got := r.send(on); len(got) != 1 || got[0] != "Clipping is on." || r.b.off.Load() {
			t.Errorf("%s: replies %v, off %v", name, got, r.b.off.Load())
		}
	}
}

func TestOnlyTheBarePairToggles(t *testing.T) {
	r := everyone(t)
	for name, ev := range map[string]chatEvent{
		"moderator": event("8", "m", "!clip off the wall play", "moderator"),
		"owner":     event(broadcaster, "owner", "!clip on fire"),
		"viewer":    event("7", "v", "!clip off the wall play"),
	} {
		if !r.clips(ev) || r.b.off.Load() {
			t.Errorf("%s: %q was not a clip request", name, ev.Message.Text)
		}
	}
	// An invisible character added by the chat client is not a third word.
	for _, suffix := range []string{" \U000E0000", " \u034f"} {
		r.b.off.Store(false)
		if got := r.send(event("8", "m", "!clip off"+suffix, "moderator")); len(got) != 1 || !r.b.off.Load() {
			t.Errorf("suffix %q: replies %v, off %v", suffix, got, r.b.off.Load())
		}
	}
}

// slowClips holds every clip until released.
type slowClips struct {
	started chan struct{}
	release chan struct{}
	sent    chan string
}

func (s slowClips) createClip(context.Context) (string, error) {
	s.started <- struct{}{}
	<-s.release
	return "https://clips.twitch.tv/SLOW", nil
}

func (s slowClips) sendChat(_ context.Context, text, _ string) error {
	s.sent <- text
	return nil
}

// startSlowClip returns a bot with one clip in progress.
func startSlowClip(t *testing.T) (*bot, slowClips) {
	log, _ := testLog(t)
	api := slowClips{started: make(chan struct{}, 4), release: make(chan struct{}), sent: make(chan string, 4)}
	b := newBot(config("!clip"), api, log)
	b.replies.gap = 0
	b.handle(context.Background(), time.Now(), event("1", "a", "!clip"))
	<-api.started
	return b, api
}

func TestNoSecondClipWhileOneIsInProgress(t *testing.T) {
	b, api := startSlowClip(t)
	later := time.Now().Add(time.Hour)
	b.now, b.cooldown.now = func() time.Time { return later }, func() time.Time { return later }
	b.handle(context.Background(), later, event("2", "b", "!clip"))
	select {
	case <-api.started:
		t.Error("started a second clip")
	case <-time.After(100 * time.Millisecond):
	}
	close(api.release)
	b.pending.Wait()
}

func TestTurnedOffDuringAClipStaysSilent(t *testing.T) {
	b, api := startSlowClip(t)
	b.handle(context.Background(), time.Now(), event(broadcaster, "owner", "!clip off"))
	close(api.release)
	b.pending.Wait()
	close(api.sent)
	var replies []string
	for text := range api.sent {
		replies = append(replies, text)
	}
	if len(replies) != 1 || replies[0] != "Clipping is off." {
		t.Errorf("replies %v", replies)
	}
}

func TestOnOffIgnoresAndKeepsTheCooldown(t *testing.T) {
	r := everyone(t)
	r.send(event(broadcaster, "owner", "!clip"))
	r.clock = r.clock.Add(time.Second)
	if got := r.send(event(broadcaster, "owner", "!clip off")); len(got) != 1 {
		t.Errorf("off during cooldown: %v", got)
	}
	if got := r.send(event(broadcaster, "owner", "!clip on")); len(got) != 1 {
		t.Errorf("on during cooldown: %v", got)
	}
	if got := r.send(event("2", "b", "!clip")); got != nil {
		t.Errorf("toggling reset the cooldown: %v", got)
	}
	// 30s after the clip: had the toggles used the cooldown, this would be refused.
	r.clock = r.clock.Add(29 * time.Second)
	if got := r.send(event("2", "b", "!clip")); len(got) != 1 {
		t.Errorf("toggling extended the cooldown: %v", got)
	}
}

func TestRepliesNeverStartACommandAndHideHostileNames(t *testing.T) {
	r := everyone(t)
	for _, status := range []int{0, http.StatusNotFound, http.StatusForbidden, http.StatusTeapot} {
		r.f.set(func() { r.f.createStatus = status })
		r.f.getCalls.Store(0)
		r.clock = r.clock.Add(time.Hour)
		got := r.send(event("7", "/ban someone", "!clip chat-SECRET"))
		if len(got) != 1 {
			t.Fatalf("status %d: replies %v", status, got)
		}
		if strings.HasPrefix(got[0], "!") || strings.HasPrefix(got[0], "/") ||
			strings.Contains(got[0], "ban someone") || strings.Contains(got[0], "SECRET") {
			t.Errorf("unsafe reply %q", got[0])
		}
	}
}

func TestDroppedReplyIsLoggedWithItsReason(t *testing.T) {
	r := everyone(t)
	r.f.dropReason = "followers_only_mode"
	r.send(event("7", "v", "!clip"))
	if !strings.Contains(r.log.String(), "followers_only_mode") {
		t.Errorf("drop reason not logged: %s", r.log)
	}
}

func TestReplacedRefreshTokenIsKeptAndWarned(t *testing.T) {
	f := newFake(t)
	f.rotate = true
	log, out := testLog(t)
	c := f.client(log)
	if _, err := c.token(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if c.refreshToken != "rt2-SECRET" || !strings.Contains(out.String(), "replaced the refresh token") {
		t.Errorf("replacement not kept or not warned: %s", out)
	}
}

func TestTransportErrorsCarryNoSecrets(t *testing.T) {
	f := newFake(t)
	log, _ := testLog(t)
	c := f.client(log)
	if _, err := c.token(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	f.srv.Close()
	_, refreshErr := c.token(context.Background(), "at-SECRET")
	c.accessToken, c.expiry = "at-SECRET", time.Now().Add(time.Hour)
	for _, err := range []error{refreshErr, c.validate(context.Background()), c.sendChat(context.Background(), "chat-SECRET", "m")} {
		if err == nil {
			t.Fatal("expected an error")
		}
		log.Error("failed", "error", err)
	}
}

func TestSettings(t *testing.T) {
	loadIDs := func(command, allow, channel, bot string) (settings, error) {
		env := map[string]string{"CLIP_COMMAND": command, "CLIP_ALLOW": allow, "TWITCH_BROADCASTER_ID": channel, "TWITCH_BOT_ID": bot}
		return loadSettings(func(k string) string { return env[k] })
	}
	load := func(command, allow string) (settings, error) { return loadIDs(command, allow, broadcaster, botID) }
	for _, ids := range [][2]string{
		{"", botID}, {broadcaster, ""}, {"owner", botID}, {broadcaster, "bot"}, {broadcaster, "-1"},
		{broadcaster, "4 56"}, {broadcaster, broadcaster}, {broadcaster, "0" + broadcaster},
	} {
		if _, err := loadIDs("!clip", "everyone", ids[0], ids[1]); err == nil {
			t.Errorf("accepted channel %q bot %q", ids[0], ids[1])
		}
	}
	if cfg, err := load("!clip", "everyone"); err != nil || cfg.broadcaster != broadcaster || cfg.botID != botID {
		t.Errorf("got %+v, %v", cfg, err)
	}
	if cfg, err := load("!clip", "everyone"); err != nil || cfg.broadcasterOnly || cfg.command != "!clip" {
		t.Errorf("got %+v, %v", cfg, err)
	}
	if cfg, err := load("!cliptest", "broadcaster"); err != nil || !cfg.broadcasterOnly {
		t.Errorf("got %+v, %v", cfg, err)
	}
	for _, bad := range [][2]string{
		{"", "everyone"}, {"clip", "everyone"}, {"!", "everyone"}, {"/clip", "everyone"}, {"!clip me", "everyone"},
		{"!clip", ""}, {"!clip", "Everyone"}, {"!clip", "mods"},
	} {
		if _, err := load(bad[0], bad[1]); err == nil {
			t.Errorf("accepted %q %q", bad[0], bad[1])
		}
	}
}
