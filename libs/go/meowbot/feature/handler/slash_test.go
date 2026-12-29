package handler

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

type reply struct {
	Type int `json:"type"`
	Data struct {
		Content string `json:"content"`
		Flags   int    `json:"flags"`
		Embeds  []struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Color       int    `json:"color"`
			Footer      struct {
				Text string `json:"text"`
			} `json:"footer"`
		} `json:"embeds"`
		Components []struct {
			Components []struct {
				CustomID string `json:"custom_id"`
				Disabled bool   `json:"disabled"`
			} `json:"components"`
		} `json:"components"`
	} `json:"data"`
}

func (r reply) buttons() (out []string) {
	for _, row := range r.Data.Components {
		for _, b := range row.Components {
			if b.Disabled {
				b.CustomID += " off"
			}
			out = append(out, b.CustomID)
		}
	}
	return out
}

// oneReply ignores the bodyless lookups discordgo makes on the way.
func oneReply(t *testing.T, bodies []string) reply {
	t.Helper()
	bodies = slices.DeleteFunc(bodies, func(b string) bool { return b == "" })
	if len(bodies) != 1 {
		t.Fatalf("want one response, got %q", bodies)
	}
	var r reply
	if err := json.Unmarshal([]byte(bodies[0]), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func wantEmbed(t *testing.T, r reply, title, description string, color int) {
	t.Helper()
	ephemeral := int(discordgo.MessageFlagsEphemeral)
	if r.Data.Flags != ephemeral || len(r.Data.Embeds) != 1 {
		t.Fatalf("want one ephemeral embed, got %+v", r.Data)
	}
	e := r.Data.Embeds[0]
	if e.Title != title || e.Description != description || e.Color != color {
		t.Fatalf("got %q %q %#x, want %q %q %#x", e.Title, e.Description, e.Color, title, description, color)
	}
}

func slash(sess *discordgo.Session, guildID, name string, perms int64, opts ...*discordgo.ApplicationCommandInteractionDataOption) {
	CommandHandler(context.Background())(sess, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:      "i",
		Token:   "tok",
		Type:    discordgo.InteractionApplicationCommand,
		GuildID: guildID,
		Member:  &discordgo.Member{User: &discordgo.User{ID: "ada"}, Permissions: perms},
		Data:    discordgo.ApplicationCommandInteractionData{Name: name, Options: opts},
	}})
}

func option(name string, value any) *discordgo.ApplicationCommandInteractionDataOption {
	kind := discordgo.ApplicationCommandOptionString
	switch value.(type) {
	case float64:
		kind = discordgo.ApplicationCommandOptionInteger
	}
	if name == "channel" {
		kind = discordgo.ApplicationCommandOptionChannel
	}
	return &discordgo.ApplicationCommandInteractionDataOption{Name: name, Type: kind, Value: value}
}

const (
	blurple = 0x5865F2
	red     = 0xED4245
)

func TestStreakCommands(t *testing.T) {
	stored := streakRow{count: 4, lastUserID: "bo", highScore: 12, highUserID: "cy"}
	for name, tc := range map[string]struct {
		command  string
		stored   streakRow
		failRead bool
		title    string
		desc     string
		color    int
	}{
		"count":        {"count", stored, false, "📈 Meow Count", "Current meow count: **4**", blurple},
		"highscore":    {"highscore", stored, false, "🏆 High Score", "High score: **12** by <@cy>", blurple},
		"no highscore": {"highscore", streakRow{}, false, "🏆 High Score", "😿 No high score yet!", blurple},
		"unreadable":   {"count", stored, true, "❌ Failed to Fetch Streak", "Couldn't fetch this server's streak. Try again later.", red},
	} {
		t.Run(name, func(t *testing.T) {
			fake, sess, responses := setupHandlerTest(t)
			guild := newGuildID()
			fake.setStreak(guild, tc.stored)
			fake.setFailStreakRead(tc.failRead)

			slash(sess, guild, tc.command, 0)

			wantEmbed(t, oneReply(t, responses()), tc.title, tc.desc, tc.color)
		})
	}
}

func TestSetup(t *testing.T) {
	const admin = discordgo.PermissionAdministrator
	channel := option("channel", "c9")
	for name, tc := range map[string]struct {
		perms   int64
		opts    []*discordgo.ApplicationCommandInteractionDataOption
		dbErr   error
		title   string
		desc    string
		color   int
		written bool
	}{
		"admin": {
			perms: admin, opts: []*discordgo.ApplicationCommandInteractionDataOption{channel}, written: true,
			title: "⚙ Setup Complete", desc: "✅ Meow channel has been set to <#c9>", color: 0x57F287,
		},
		// Manage Server is not enough.
		"not an admin": {
			perms: discordgo.PermissionManageGuild, opts: []*discordgo.ApplicationCommandInteractionDataOption{channel},
			title: "🚫 Permission Denied", desc: "You need to be a server admin to use this command.", color: blurple,
		},
		"no channel": {
			perms: admin,
			title: "⚠️ Invalid Usage", desc: "You must provide a channel using `/setup channel:#channel-name`.", color: 0xffff00,
		},
		"database down": {
			perms: admin, opts: []*discordgo.ApplicationCommandInteractionDataOption{channel},
			dbErr: errors.New("connection refused"), written: true,
			title: "❌ Failed to Set Channel", color: red,
			desc: "Failed to set meow channel. Try again later.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake, sess, responses := setupHandlerTest(t)
			fake.stub = func(string, []driver.Value) ([][]driver.Value, bool, error) { return nil, true, tc.dbErr }

			slash(sess, "g1", "setup", tc.perms, tc.opts...)

			wantEmbed(t, oneReply(t, responses()), tc.title, tc.desc, tc.color)
			if !tc.written {
				if len(fake.calls) != 0 {
					t.Fatalf("database touched: %v", fake.calls)
				}
				return
			}
			if len(fake.calls) != 1 || !strings.HasPrefix(fake.calls[0].query, "INSERT INTO guild_channels ") ||
				!reflect.DeepEqual(fake.calls[0].args, []driver.Value{"g1", "c9"}) {
				t.Fatalf("calls %v", fake.calls)
			}
		})
	}
}

func TestStats(t *testing.T) {
	const counts = "📈 Total Meows: 9\n✅ Successful Meows: 7\n❌ Failed Meows: 2\n🔁 Highest Streak: 5\n🔥 Current Streak: 3\n⏱️ Last Meow: "
	row := func(last driver.Value) [][]driver.Value {
		return [][]driver.Value{{"g1", "ada", int64(7), int64(2), int64(9), int64(3), int64(5), last, nil}}
	}
	for name, tc := range map[string]struct {
		scope string
		rows  [][]driver.Value
		dbErr error
		args  []driver.Value
		title string
		desc  string
		color int
	}{
		"this server": {
			rows: row(time.Now().Add(-90 * time.Second)), args: []driver.Value{"g1", "ada"},
			title: "📊 **Your Meows — Guild Stats**", desc: counts + "1m30s ago", color: blurple,
		},
		"global": {
			scope: "global", rows: row(nil), args: []driver.Value{"ada"},
			title: "📊 **Your Meows — Global Stats**", desc: counts + "N/A", color: blurple,
		},
		// The global query groups by user, so it has no row at all here.
		"global without meows": {
			scope: "global", args: []driver.Value{"ada"},
			title: "📊 **Your Meows — Global Stats**", color: blurple,
			desc: "📈 Total Meows: 0\n✅ Successful Meows: 0\n❌ Failed Meows: 0\n🔁 Highest Streak: 0\n🔥 Current Streak: 0\n⏱️ Last Meow: N/A",
		},
		"database down": {
			dbErr: errors.New("connection refused"), args: []driver.Value{"g1", "ada"},
			title: "❌ Failed to Fetch Stats", color: red,
			desc: "Couldn't fetch your stats. Try again later.",
		},
		"global, database down": {
			scope: "global", dbErr: errors.New("connection refused"), args: []driver.Value{"ada"},
			title: "❌ Failed to Fetch Stats", color: red,
			desc: "Couldn't fetch your stats. Try again later.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake, sess, responses := setupHandlerTest(t)
			fake.stub = func(string, []driver.Value) ([][]driver.Value, bool, error) { return tc.rows, true, tc.dbErr }
			var opts []*discordgo.ApplicationCommandInteractionDataOption
			if tc.scope != "" {
				opts = append(opts, option("scope", tc.scope))
			}

			slash(sess, "g1", "stats", 0, opts...)

			wantEmbed(t, oneReply(t, responses()), tc.title, tc.desc, tc.color)
			if len(fake.calls) != 1 || !reflect.DeepEqual(fake.calls[0].args, tc.args) {
				t.Fatalf("calls %v, want args %v", fake.calls, tc.args)
			}
		})
	}
}

// board answers the three leaderboard statements: a page holding bo and ada, a
// total of 12 players and the caller's rank of 7. Statements containing failOn
// fail instead.
func board(failOn string) func(string, []driver.Value) ([][]driver.Value, bool, error) {
	return func(q string, _ []driver.Value) ([][]driver.Value, bool, error) {
		switch {
		case failOn != "" && strings.Contains(q, failOn):
			return nil, true, errors.New("connection refused")
		case strings.Contains(q, "COUNT(*)"):
			return [][]driver.Value{{int64(12)}}, true, nil
		case strings.Contains(q, "RANK()"):
			return [][]driver.Value{{int64(7)}}, true, nil
		case strings.Contains(q, "LIMIT 0 "):
			return nil, true, nil
		}
		return [][]driver.Value{
			{"bo", "bo", time.Time{}, int64(30)},
			{"ada", "ada", time.Time{}, int64(20)},
		}, true, nil
	}
}

// wantPageQuery finds the statement that fetched the page shown.
func wantPageQuery(t *testing.T, calls []dbCall, column, window string, args ...driver.Value) {
	t.Helper()
	for _, c := range calls {
		if strings.Contains(c.query, "SUM(ugs."+column+") AS value") && strings.HasSuffix(c.query, window) {
			if len(c.args) != len(args) || (len(args) > 0 && !reflect.DeepEqual(c.args, args)) {
				t.Fatalf("page args %v, want %v", c.args, args)
			}
			return
		}
	}
	t.Fatalf("no %s query ending %q in %v", column, window, calls)
}

func TestLeaderboardCommandClampsThePage(t *testing.T) {
	for name, tc := range map[string]struct {
		page    float64
		window  string
		ranks   int
		footer  string
		buttons []string
	}{
		"past the end": {
			page: 99, window: "LIMIT 5 OFFSET 10", ranks: 11,
			footer: "📄 Page 3 — Showing ranks 11–12 of 12 | Your Rank: #7",
			buttons: []string{"lb_goto:1:global:success", "lb_prev:3:global:success",
				"lb_next:3:global:success off", "lb_goto:3:global:success off"},
		},
		"before the start": {
			page: -2, window: "LIMIT 5 OFFSET 0", ranks: 1,
			footer: "📄 Page 1 — Showing ranks 1–2 of 12 | Your Rank: #7",
			buttons: []string{"lb_goto:1:global:success off", "lb_prev:1:global:success off",
				"lb_next:1:global:success", "lb_goto:3:global:success"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake, sess, responses := setupHandlerTest(t)
			fake.stub = board("")

			slash(sess, "g1", "leaderboard", 0,
				option("scope", "global"), option("metric", "success"), option("page", tc.page))

			r := oneReply(t, responses())
			// The caller is the only row marked with a crown.
			wantEmbed(t, r, "🏆 Most Successful Meows — Global Leaderboard 🌐",
				fmt.Sprintf("**%2d.** <@bo> — 30\n**%2d.** 👑 <@ada> — 20\n", tc.ranks, tc.ranks+1), 0x00cc66)
			if got := r.Data.Embeds[0].Footer.Text; got != tc.footer {
				t.Errorf("footer %q, want %q", got, tc.footer)
			}
			if got := r.buttons(); !slices.Equal(got, tc.buttons) {
				t.Errorf("buttons %q, want %q", got, tc.buttons)
			}
			wantPageQuery(t, fake.calls, "successful_meows", tc.window)
		})
	}
}

func TestLeaderboardCommandWithoutRowsOrDatabase(t *testing.T) {
	const failed = "Something went wrong while retrieving leaderboard data."
	for name, tc := range map[string]struct {
		stub        func(string, []driver.Value) ([][]driver.Value, bool, error)
		title, desc string
		color       int
	}{
		"nobody yet": {
			func(q string, _ []driver.Value) ([][]driver.Value, bool, error) {
				if strings.Contains(q, "COUNT(*)") {
					return [][]driver.Value{{int64(0)}}, true, nil
				}
				return nil, true, nil
			},
			"📉 Empty Leaderboard", "No one has meowed yet! Be the first.", 0xFEE75C,
		},
		"count fails":      {board("COUNT(*)"), "❌ Failed to Fetch Leaderboard", failed, red},
		"page query fails": {board("LIMIT 5 "), "❌ Failed to Fetch Leaderboard", failed, red},
	} {
		t.Run(name, func(t *testing.T) {
			fake, sess, responses := setupHandlerTest(t)
			fake.stub = tc.stub

			slash(sess, "g1", "leaderboard", 0)

			wantEmbed(t, oneReply(t, responses()), tc.title, tc.desc, tc.color)
		})
	}
}

func pressButton(sess *discordgo.Session, customID string) {
	ComponentHandler(context.Background())(sess, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:      "i",
		Token:   "tok",
		Type:    discordgo.InteractionMessageComponent,
		GuildID: "g1",
		Member:  &discordgo.Member{User: &discordgo.User{ID: "ada"}},
		Data:    discordgo.MessageComponentInteractionData{CustomID: customID},
	}})
}

func TestLeaderboardButtons(t *testing.T) {
	for customID, window := range map[string]string{
		"lb_next:1:guild:fail": "LIMIT 5 OFFSET 5",
		"lb_prev:3:guild:fail": "LIMIT 5 OFFSET 5",
		"lb_prev:1:guild:fail": "LIMIT 5 OFFSET 0",
		"lb_goto:3:guild:fail": "LIMIT 5 OFFSET 10",
		"lb_goto:x:guild:fail": "LIMIT 5 OFFSET 0",
	} {
		t.Run(customID, func(t *testing.T) {
			fake, sess, responses := setupHandlerTest(t)
			fake.stub = board("")

			pressButton(sess, customID)

			r := oneReply(t, responses())
			if r.Type != int(discordgo.InteractionResponseUpdateMessage) || len(r.Data.Embeds) != 1 {
				t.Fatalf("want the message updated, got %+v", r)
			}
			wantPageQuery(t, fake.calls, "failed_meows", window, "g1")
		})
	}

	t.Run("database down", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)
		fake.stub = board("LIMIT 5 ")

		pressButton(sess, "lb_next:1:guild:total")

		if r := oneReply(t, responses()); r.Data.Content != "⚠️ Couldn't load that page of the leaderboard." {
			t.Fatalf("got %+v", r.Data)
		}
	})

	t.Run("not a leaderboard button", func(t *testing.T) {
		fake, sess, responses := setupHandlerTest(t)

		pressButton(sess, "lb_next:1:guild")
		pressButton(sess, "other:1:guild:total")

		if len(responses()) != 0 || len(fake.calls) != 0 {
			t.Fatalf("responses %q, calls %v", responses(), fake.calls)
		}
	})
}
