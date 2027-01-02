package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"libs/go/meowbot/util"
)

func TestMeowRegex(t *testing.T) {
	cases := []struct {
		input  string
		should bool
	}{
		{"meow", true},
		{"MEOW", true},
		{"MEEEOOOWWWW", true},
		{"mEoW", true},
		{" meow  ", true}, // whitespace is trimmed in your handler
		{"meow1", false},
		{"m e o w", false},
		{"moo", false},
		{"woof", false},
		{"", false},
	}

	for _, c := range cases {
		// simulate your handler's normalization
		norm := strings.ToLower(strings.TrimSpace(c.input))
		matched := meowRegex.MatchString(norm)
		if matched != c.should {
			t.Errorf("meowRegex.MatchString(%q) = %v, want %v", c.input, matched, c.should)
		}
	}
}

// captureReplies lets messages and reactions through to a fake Discord that
// answers sends with sendStatus, and returns them in the order they were made.
func captureReplies(sess *discordgo.Session, sendStatus int) func() []string {
	// setupHandlerTest restores this.
	util.Cfg.IsProd = true

	const channel = "/channels/" + testChannel + "/messages"
	var calls []string
	sess.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_, path, _ := strings.Cut(r.URL.Path, channel)
		status, body := http.StatusNoContent, ""
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, channel):
			var msg struct{ Content string }
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				return nil, err
			}
			calls = append(calls, "say "+msg.Content)
			status, body = sendStatus, `{"id":"1"}`
		case r.Method == http.MethodPut && strings.HasPrefix(path, "/m/reactions/"):
			emoji := strings.TrimSuffix(strings.TrimPrefix(path, "/m/reactions/"), "/@me")
			calls = append(calls, "react "+emoji)
		default:
			calls = append(calls, "unexpected "+r.Method+" "+r.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
	return func() []string { return calls }
}

// wantReplies compares calls with want, where a leading "say *" matches any
// start, because the count message opens with a random emoji.
func wantReplies(t *testing.T, calls, want []string) {
	t.Helper()
	ok := len(calls) == len(want)
	for i := 0; ok && i < len(want); i++ {
		if end, random := strings.CutPrefix(want[i], "say *"); random {
			ok = strings.HasPrefix(calls[i], "say ") && strings.HasSuffix(calls[i], end)
		} else {
			ok = calls[i] == want[i]
		}
	}
	if !ok {
		t.Fatalf("Discord calls %q, want %q", calls, want)
	}
}

func TestRepliesToMessages(t *testing.T) {
	cases := []struct {
		name               string
		stored             streakRow
		content            string
		failRead, failSave bool
		want               []string
	}{
		{
			name:    "ordinary meow",
			stored:  streakRow{count: 2, lastUserID: "bo", highScore: 9, highUserID: "bo"},
			content: "meow",
			want:    []string{"say * **meow** x3!", "react 🐱"},
		},
		{
			name:    "new high score",
			stored:  streakRow{count: 10, lastUserID: "bo", highScore: 10, highUserID: "bo"},
			content: "meow",
			want:    []string{"say 🏆 New high score: 11 meows by ada!", "say * **meow** x11!", "react 🐱"},
		},
		{
			name:    "second meow in a row",
			stored:  streakRow{count: 2, lastUserID: "ada", highScore: 9, highUserID: "bo"},
			content: "meow",
			want:    []string{"react ❌", "say 😾 You can't meow twice in a row!"},
		},
		{
			name:    "not a meow",
			stored:  streakRow{count: 2, lastUserID: "bo", highScore: 9, highUserID: "bo"},
			content: "woof",
			want:    []string{"react ❌", "say ❌ No meow? Resetting."},
		},
		{
			name:     "meow while the streak cannot be read",
			content:  "meow",
			failRead: true,
		},
		{
			name:     "other message while the streak cannot be read",
			content:  "woof",
			failRead: true,
		},
		{
			name:     "meow while the streak cannot be saved",
			stored:   streakRow{count: 2, lastUserID: "bo", highScore: 9, highUserID: "bo"},
			content:  "meow",
			failSave: true,
			want:     []string{"say * **meow** x3!", "react 🐱"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake, sess, _ := setupHandlerTest(t)
			replies := captureReplies(sess, http.StatusOK)
			guildID := newGuildID()
			fake.setStreak(guildID, c.stored)
			fake.setFailStreakRead(c.failRead)
			fake.setFailStreakSave(c.failSave)

			sendTestMessage(sess, guildID, "ada", c.content)

			wantReplies(t, replies(), c.want)
		})
	}
}

func TestNoCatReactionWhenTheCountIsNotSent(t *testing.T) {
	fake, sess, _ := setupHandlerTest(t)
	replies := captureReplies(sess, http.StatusForbidden)
	guildID := newGuildID()
	fake.setStreak(guildID, streakRow{count: 2, lastUserID: "bo", highScore: 9, highUserID: "bo"})

	sendTestMessage(sess, guildID, "ada", "meow")

	wantReplies(t, replies(), []string{"say * **meow** x3!"})
}

func TestBotsAndOtherChannelsAreIgnored(t *testing.T) {
	cases := []struct {
		name, channelID string
		bot             bool
	}{
		{"bot", testChannel, true},
		{"other channel", "general", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake, sess, _ := setupHandlerTest(t)
			replies := captureReplies(sess, http.StatusOK)
			guildID := newGuildID()
			before := streakRow{count: 2, lastUserID: "bo", highScore: 9, highUserID: "bo"}
			fake.setStreak(guildID, before)

			MessageHandler(context.Background())(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
				ID:        "m",
				GuildID:   guildID,
				ChannelID: c.channelID,
				Content:   "meow",
				Author:    &discordgo.User{ID: "ada", Username: "ada", Bot: c.bot},
			}})

			wantReplies(t, replies(), nil)
			if row := fake.streak(guildID); row != before {
				t.Fatalf("stored %+v, want %+v", row, before)
			}
		})
	}
}

func TestMessageHonorsGuildWhitelist(t *testing.T) {
	before := streakRow{count: 2, lastUserID: "bo", highScore: 9, highUserID: "bo"}
	send := func(sess *discordgo.Session, guildID string) {
		MessageHandler(context.Background())(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
			ID:        "m",
			GuildID:   guildID,
			ChannelID: testChannel,
			Content:   "meow",
			Author:    &discordgo.User{ID: "ada", Username: "ada"},
		}})
	}

	t.Run("non-production unlisted guild is silent", func(t *testing.T) {
		fake, sess, _ := setupHandlerTest(t)
		replies := captureReplies(sess, http.StatusOK)
		listed, guildID := newGuildID(), newGuildID()
		withGuildAccess(t, false, []string{listed})
		fake.setStreak(guildID, before)

		send(sess, guildID)

		wantReplies(t, replies(), nil)
		if len(fake.calls) != 0 {
			t.Fatalf("database touched: %v", fake.calls)
		}
		if row := fake.streak(guildID); row != before {
			t.Fatalf("stored %+v, want %+v", row, before)
		}
	})

	t.Run("non-production listed guild is answered", func(t *testing.T) {
		fake, sess, _ := setupHandlerTest(t)
		replies := captureReplies(sess, http.StatusOK)
		guildID := newGuildID()
		withGuildAccess(t, false, []string{guildID})
		fake.setStreak(guildID, before)

		send(sess, guildID)

		wantReplies(t, replies(), []string{"say * **meow** x3!", "react 🐱"})
	})

	t.Run("production answers any guild", func(t *testing.T) {
		fake, sess, _ := setupHandlerTest(t)
		replies := captureReplies(sess, http.StatusOK)
		withGuildAccess(t, true, nil)
		guildID := newGuildID()
		fake.setStreak(guildID, before)

		send(sess, guildID)

		wantReplies(t, replies(), []string{"say * **meow** x3!", "react 🐱"})
	})

	t.Run("non-production direct message stays silent", func(t *testing.T) {
		fake, sess, _ := setupHandlerTest(t)
		replies := captureReplies(sess, http.StatusOK)
		withGuildAccess(t, false, []string{"listed"})

		send(sess, "")

		wantReplies(t, replies(), nil)
		if len(fake.calls) != 0 {
			t.Fatalf("database touched: %v", fake.calls)
		}
	})
}
