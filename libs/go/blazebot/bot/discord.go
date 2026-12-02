// Package bot is blazebot's core: the Discord REST surface, the event Router
// and the Module contract every feature implements.
package bot

import (
	"time"

	"github.com/bwmarrin/discordgo"
)

// Discord is the REST subset blazebot uses; *discordgo.Session satisfies it.
// Modules call Discord only through this interface so tests can record calls.
//
// To add a method, copy the exact discordgo signature here and implement it on
// bottest.FakeDiscord. Both lists are alphabetical so parallel additions merge.
type Discord interface {
	ApplicationCommandBulkOverwrite(appID, guildID string, commands []*discordgo.ApplicationCommand, options ...discordgo.RequestOption) ([]*discordgo.ApplicationCommand, error)
	ChannelMessageDelete(channelID, messageID string, options ...discordgo.RequestOption) error
	ChannelMessageEditComplex(m *discordgo.MessageEdit, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error)
	FollowupMessageCreate(interaction *discordgo.Interaction, wait bool, data *discordgo.WebhookParams, options ...discordgo.RequestOption) (*discordgo.Message, error)
	GuildMember(guildID, userID string, options ...discordgo.RequestOption) (*discordgo.Member, error)
	GuildMemberRoleAdd(guildID, userID, roleID string, options ...discordgo.RequestOption) error
	GuildMemberRoleRemove(guildID, userID, roleID string, options ...discordgo.RequestOption) error
	// HeartbeatLatency is read from the gateway connection, not over REST.
	HeartbeatLatency() time.Duration
	InteractionRespond(interaction *discordgo.Interaction, resp *discordgo.InteractionResponse, options ...discordgo.RequestOption) error
	InteractionResponseEdit(interaction *discordgo.Interaction, newresp *discordgo.WebhookEdit, options ...discordgo.RequestOption) (*discordgo.Message, error)
	UserChannelCreate(recipientID string, options ...discordgo.RequestOption) (*discordgo.Channel, error)
}

var _ Discord = (*discordgo.Session)(nil)

// Intents are the gateway intents blazebot identifies with. GuildMembers,
// GuildPresences and MessageContent are privileged and must also be enabled for
// the application in the Discord developer portal. GuildModeration delivers
// GuildAuditLogEntryCreate, which additionally needs View Audit Log.
const Intents = discordgo.IntentGuilds |
	discordgo.IntentGuildMembers |
	discordgo.IntentGuildPresences |
	discordgo.IntentGuildMessages |
	discordgo.IntentMessageContent |
	discordgo.IntentGuildModeration
