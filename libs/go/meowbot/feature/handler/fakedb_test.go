package handler

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"libs/go/meowbot/feature/db"
	"libs/go/meowbot/util"
)

const testChannel = "meow-channel"

var guildSeq atomic.Int64

// newGuildID keeps tests apart in the state cache, which lives as long as the
// test process.
func newGuildID() string { return fmt.Sprintf("guild-%d", guildSeq.Add(1)) }

type streakRow struct {
	count      int64
	lastUserID string
	highScore  int64
	highUserID string
}

// fakeDB is a database/sql connector that models only the guild_streaks table,
// so the real handlers run unchanged without Postgres.
type fakeDB struct {
	mu             sync.Mutex
	streaks        map[string]streakRow
	failStreakRead bool
	failStreakSave bool
	jitter         bool
	// stub answers statements ahead of the streak model; ok false falls
	// through to it. A write ignores the rows.
	stub  func(query string, args []driver.Value) (rows [][]driver.Value, ok bool, err error)
	calls []dbCall
}

type dbCall struct {
	query string
	args  []driver.Value
}

func (f *fakeDB) stubbed(query string, named []driver.NamedValue) ([][]driver.Value, bool, error) {
	args := make([]driver.Value, len(named))
	for i, a := range named {
		args[i] = a.Value
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, dbCall{strings.Join(strings.Fields(query), " "), args})
	if f.stub == nil {
		return nil, false, nil
	}
	return f.stub(query, args)
}

func (f *fakeDB) Connect(context.Context) (driver.Conn, error) { return fakeConn{f}, nil }
func (f *fakeDB) Driver() driver.Driver                        { return nil }

func (f *fakeDB) streak(guildID string) streakRow {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streaks[guildID]
}

func (f *fakeDB) setStreak(guildID string, row streakRow) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streaks[guildID] = row
}

func (f *fakeDB) setFailStreakRead(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStreakRead = fail
}

func (f *fakeDB) setFailStreakSave(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failStreakSave = fail
}

func (f *fakeDB) savesFail() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failStreakSave
}

type fakeConn struct{ f *fakeDB }

func (fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (fakeConn) Close() error                        { return nil }
func (fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }

func (c fakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if _, ok, err := c.f.stubbed(query, args); ok {
		return driver.RowsAffected(1), err
	}
	if strings.Contains(query, "INSERT INTO guild_streaks") {
		if c.f.savesFail() {
			return nil, errors.New("connection refused")
		}
		if c.f.jitter {
			time.Sleep(time.Duration(rand.Intn(2000)) * time.Microsecond)
		}
		c.f.setStreak(args[0].Value.(string), streakRow{
			count:      args[1].Value.(int64),
			lastUserID: args[2].Value.(string),
			highScore:  args[3].Value.(int64),
			highUserID: args[4].Value.(string),
		})
	}
	return driver.RowsAffected(1), nil
}

func (c fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if rows, ok, err := c.f.stubbed(query, args); ok {
		if err != nil {
			return nil, err
		}
		out := &fakeRows{rows: rows}
		if len(rows) > 0 {
			out.cols = make([]string, len(rows[0]))
		}
		return out, nil
	}
	switch {
	case strings.Contains(query, "FROM guild_channels"):
		return &fakeRows{cols: []string{"channel_id"}, rows: [][]driver.Value{{testChannel}}}, nil
	case strings.Contains(query, "FROM guild_streaks"):
		c.f.mu.Lock()
		defer c.f.mu.Unlock()
		if c.f.failStreakRead {
			return nil, errors.New("connection refused")
		}
		guildID := args[0].Value.(string)
		out := &fakeRows{cols: []string{"guild_id", "meow_count", "last_user_id", "high_score", "high_score_user_id"}}
		if row, ok := c.f.streaks[guildID]; ok {
			out.rows = [][]driver.Value{{guildID, row.count, row.lastUserID, row.highScore, row.highUserID}}
		}
		return out, nil
	}
	return nil, errors.New("unexpected query: " + query)
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(dest, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// setupHandlerTest installs the fake DB and returns a session that never
// reaches Discord, plus the bodies of any interaction responses it sent.
func setupHandlerTest(t *testing.T) (*fakeDB, *discordgo.Session, func() []string) {
	t.Helper()

	fake := &fakeDB{streaks: map[string]streakRow{}}
	prevDB, prevProd, prevGuilds := db.DB, util.Cfg.IsProd, util.Cfg.Whitelist.Guilds
	db.DB = sql.OpenDB(fake)
	// Existing command tests expect every guild to be served; whitelist cases
	// set mode and the list themselves.
	util.Cfg.IsProd = true
	util.InitEmojis()
	t.Cleanup(func() {
		_ = db.DB.Close()
		db.DB, util.Cfg.IsProd, util.Cfg.Whitelist.Guilds = prevDB, prevProd, prevGuilds
	})

	var mu sync.Mutex
	var responses []string
	sess, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	sess.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		responses = append(responses, string(body))
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: http.Header{}}, nil
	})}

	return fake, sess, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), responses...)
	}
}

func sendTestMessage(sess *discordgo.Session, guildID, userID, content string) {
	MessageHandler(context.Background())(sess, &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        "m",
		GuildID:   guildID,
		ChannelID: testChannel,
		Content:   content,
		Author:    &discordgo.User{ID: userID, Username: userID},
	}})
}

func runTestCommand(sess *discordgo.Session, guildID, name string) {
	CommandHandler(context.Background())(sess, &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:      "i",
		Token:   "tok",
		Type:    discordgo.InteractionApplicationCommand,
		GuildID: guildID,
		Data:    discordgo.ApplicationCommandInteractionData{Name: name},
	}})
}
