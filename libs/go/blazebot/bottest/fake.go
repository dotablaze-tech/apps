// Package bottest is a fake Discord gateway for module tests: FakeDiscord
// records REST calls and Gateway dispatches events through a real Router.
package bottest

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"libs/go/blazebot/bot"
)

// ErrNotFound is returned for objects the fake was not given.
var ErrNotFound = errors.New("bottest: not found")

// Call is one recorded REST call. Args holds the method's parameters in
// order, without the trailing RequestOptions.
type Call struct {
	Method string
	Args   []any
}

// FakeDiscord implements bot.Discord in memory. The zero value is ready.
type FakeDiscord struct {
	// Calls lists REST calls in order. Read it directly once dispatch has
	// returned; use CallsTo while goroutines may still be calling.
	Calls []Call
	// Errs makes the named method fail. The call is still recorded.
	Errs map[string]error
	// Latency is what HeartbeatLatency returns.
	Latency time.Duration

	mu      sync.Mutex
	members map[[2]string]*discordgo.Member
	nextID  int
}

var _ bot.Discord = (*FakeDiscord)(nil)

// AddMember makes GuildMember return m for its guild and user.
func (f *FakeDiscord) AddMember(m *discordgo.Member) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.members == nil {
		f.members = map[[2]string]*discordgo.Member{}
	}
	f.members[[2]string{m.GuildID, m.User.ID}] = m
}

// CallsTo returns the recorded calls to method.
func (f *FakeDiscord) CallsTo(method string) []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.Calls), func(c Call) bool { return c.Method != method })
}

// Reset forgets recorded calls.
func (f *FakeDiscord) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = nil
}

func (f *FakeDiscord) record(method string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, Call{Method: method, Args: args})
	return f.Errs[method]
}

func (f *FakeDiscord) newID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	return "fake-" + strconv.Itoa(f.nextID)
}

// ApplicationCommandBulkOverwrite records the call and echoes commands.
func (f *FakeDiscord) ApplicationCommandBulkOverwrite(appID, guildID string, commands []*discordgo.ApplicationCommand, _ ...discordgo.RequestOption) ([]*discordgo.ApplicationCommand, error) {
	if err := f.record("ApplicationCommandBulkOverwrite", appID, guildID, commands); err != nil {
		return nil, err
	}
	return commands, nil
}

// ChannelMessageDelete records the call.
func (f *FakeDiscord) ChannelMessageDelete(channelID, messageID string, _ ...discordgo.RequestOption) error {
	return f.record("ChannelMessageDelete", channelID, messageID)
}

// ChannelMessageEditComplex records the call and returns the edited message.
func (f *FakeDiscord) ChannelMessageEditComplex(m *discordgo.MessageEdit, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	if err := f.record("ChannelMessageEditComplex", m); err != nil {
		return nil, err
	}
	out := &discordgo.Message{ID: m.ID, ChannelID: m.Channel}
	if m.Content != nil {
		out.Content = *m.Content
	}
	if m.Embeds != nil {
		out.Embeds = *m.Embeds
	}
	return out, nil
}

// ChannelMessageSendComplex records the call and returns a message with a
// fresh ID.
func (f *FakeDiscord) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	if err := f.record("ChannelMessageSendComplex", channelID, data); err != nil {
		return nil, err
	}
	return &discordgo.Message{ID: f.newID(), ChannelID: channelID, Content: data.Content, Embeds: data.Embeds}, nil
}

// FollowupMessageCreate records the call and returns a new message.
func (f *FakeDiscord) FollowupMessageCreate(interaction *discordgo.Interaction, wait bool, data *discordgo.WebhookParams, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	if err := f.record("FollowupMessageCreate", interaction, wait, data); err != nil {
		return nil, err
	}
	return &discordgo.Message{ID: f.newID(), Content: data.Content, Embeds: data.Embeds}, nil
}

// GuildMember returns a member given to AddMember, else ErrNotFound.
func (f *FakeDiscord) GuildMember(guildID, userID string, _ ...discordgo.RequestOption) (*discordgo.Member, error) {
	if err := f.record("GuildMember", guildID, userID); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if m, ok := f.members[[2]string{guildID, userID}]; ok {
		return m, nil
	}
	return nil, ErrNotFound
}

// GuildMemberRoleAdd records the call.
func (f *FakeDiscord) GuildMemberRoleAdd(guildID, userID, roleID string, _ ...discordgo.RequestOption) error {
	return f.record("GuildMemberRoleAdd", guildID, userID, roleID)
}

// GuildMemberRoleRemove records the call.
func (f *FakeDiscord) GuildMemberRoleRemove(guildID, userID, roleID string, _ ...discordgo.RequestOption) error {
	return f.record("GuildMemberRoleRemove", guildID, userID, roleID)
}

// HeartbeatLatency returns Latency and is not recorded.
func (f *FakeDiscord) HeartbeatLatency() time.Duration { return f.Latency }

// InteractionRespond records the call.
func (f *FakeDiscord) InteractionRespond(interaction *discordgo.Interaction, resp *discordgo.InteractionResponse, _ ...discordgo.RequestOption) error {
	return f.record("InteractionRespond", interaction, resp)
}

// InteractionResponseEdit records the call and returns a new message.
func (f *FakeDiscord) InteractionResponseEdit(interaction *discordgo.Interaction, newresp *discordgo.WebhookEdit, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	if err := f.record("InteractionResponseEdit", interaction, newresp); err != nil {
		return nil, err
	}
	return &discordgo.Message{ID: f.newID()}, nil
}

// UserChannelCreate records the call and returns the user's DM channel, whose
// ID is "dm-" plus the user ID.
func (f *FakeDiscord) UserChannelCreate(recipientID string, _ ...discordgo.RequestOption) (*discordgo.Channel, error) {
	if err := f.record("UserChannelCreate", recipientID); err != nil {
		return nil, err
	}
	return &discordgo.Channel{ID: "dm-" + recipientID, Type: discordgo.ChannelTypeDM}, nil
}
