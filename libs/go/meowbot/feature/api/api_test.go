package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"libs/go/meowbot/feature/db"
)

// fakeDB is a minimal database/sql driver for testing the API handlers.
// It supports only the queries used by the handlers in this package.
type fakeDB struct {
	mu              sync.Mutex
	guildStats      *db.GuildStats
	userStats       *db.UserGlobalStats
	leaderboard     []db.LeaderboardEntry
	users           []*db.User
	guilds          []*db.Guild
	failPing        bool
	failGlobal      bool
	failGetGuild    bool
	failGetUser     bool
	failLeaderboard bool
	totalMeows      int
	failPerGuild    bool
	args            [][]driver.NamedValue
	unexpected      []string
}

func (f *fakeDB) Connect(context.Context) (driver.Conn, error) { return fakeConn{f: f}, nil }
func (*fakeDB) Driver() driver.Driver                          { return nil }

type fakeConn struct{ f *fakeDB }

func (fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (fakeConn) Close() error                        { return nil }
func (fakeConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }

// Ping implements driver.Pinger to support PingContext.
func (c fakeConn) Ping(context.Context) error {
	if c.f.failPing {
		return errors.New("connection refused")
	}
	return nil
}

func (c fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	c.f.args = append(c.f.args, args)
	query = strings.Join(strings.Fields(query), " ")

	switch {
	case strings.Contains(query, "SELECT COUNT(*) FROM guilds"):
		if c.f.failGlobal {
			return nil, errors.New("db error guilds count")
		}
		count := len(c.f.guilds)
		return &fakeRows{cols: []string{"count"}, rows: [][]driver.Value{{count}}}, nil

	case strings.Contains(query, "SELECT COUNT(*) FROM users"):
		if c.f.failGlobal {
			return nil, errors.New("db error users count")
		}
		count := len(c.f.users)
		return &fakeRows{cols: []string{"count"}, rows: [][]driver.Value{{count}}}, nil

	case strings.Contains(query, "SELECT COALESCE(SUM(total_meows)"):
		if c.f.failGlobal {
			return nil, errors.New("db error meows sum")
		}
		return &fakeRows{cols: []string{"sum"}, rows: [][]driver.Value{{c.f.totalMeows}}}, nil

	case strings.Contains(query, "FROM guild_streaks"):
		if c.f.failGetGuild {
			return nil, errors.New("db error guild")
		}
		rows := &fakeRows{cols: []string{"id", "created_at", "meow_count", "last_id", "last_username", "last_created_at", "high_score", "high_id", "high_username", "high_created_at", "total_meows", "successful_meows", "failed_meows"}}
		if gs := c.f.guildStats; gs != nil {
			row := []driver.Value{gs.Guild.ID, gs.Guild.CreatedAt, gs.CurrentStreak}
			row = append(row, nullableUser(gs.LastUser)...)
			row = append(row, gs.HighScore)
			row = append(row, nullableUser(gs.HighScoreUser)...)
			rows.rows = [][]driver.Value{append(row, gs.TotalMeows, gs.SuccessfulMeows, gs.FailedMeows)}
		}
		return rows, nil

	case strings.Contains(query, "GROUP BY u.id") && strings.Contains(query, "LIMIT"):
		// Leaderboard query: SELECT u.id, u.username, u.created_at, SUM(ugs.total_meows) as total FROM user_guild_stats ugs JOIN users u ON ugs.user_id = u.id GROUP BY u.id, u.username, u.created_at ORDER BY total DESC LIMIT $1;
		if c.f.failLeaderboard {
			return nil, errors.New("db error leaderboard")
		}
		var rows [][]driver.Value
		for _, entry := range c.f.leaderboard {
			rows = append(rows, []driver.Value{entry.User.ID, entry.User.Username, entry.User.CreatedAt, entry.TotalMeows})
		}
		return &fakeRows{cols: []string{"u.id", "u.username", "u.created_at", "total"}, rows: rows}, nil

	case strings.Contains(query, "FROM users u") && strings.Contains(query, "LEFT JOIN user_guild_stats"):
		// User global stats query: SELECT ... FROM users u LEFT JOIN user_guild_stats ugs ON u.id = ugs.user_id WHERE u.id = $1 GROUP BY ...
		if c.f.failGetUser {
			return nil, errors.New("db error user")
		}
		if c.f.userStats == nil {
			return &fakeRows{cols: make([]string, 7)}, nil
		}
		us := c.f.userStats
		return &fakeRows{
			cols: []string{"u.id", "u.username", "u.created_at", "sum_successful", "sum_failed", "sum_total", "max_streak"},
			rows: [][]driver.Value{{us.UserID, us.Username, us.CreatedAt, us.SuccessfulMeows, us.FailedMeows, us.TotalMeows, us.HighestStreak}},
		}, nil

	case strings.Contains(query, "SELECT id, username, created_at FROM users"):
		// GetAllUsers
		if c.f.failGlobal {
			return nil, errors.New("db error users")
		}
		var rows [][]driver.Value
		for _, u := range c.f.users {
			rows = append(rows, []driver.Value{u.ID, u.Username, u.CreatedAt})
		}
		return &fakeRows{cols: []string{"id", "username", "created_at"}, rows: rows}, nil

	case strings.Contains(query, "SELECT id, created_at FROM guilds"):
		// GetAllGuilds
		if c.f.failGetGuild {
			return nil, errors.New("db error guilds")
		}
		var rows [][]driver.Value
		for _, g := range c.f.guilds {
			rows = append(rows, []driver.Value{g.ID, g.CreatedAt})
		}
		return &fakeRows{cols: []string{"id", "created_at"}, rows: rows}, nil

	case strings.Contains(query, "SELECT guild_id, successful_meows") && strings.Contains(query, "WHERE user_id"):
		// GetUserPerGuildStats
		if c.f.failPerGuild {
			return nil, errors.New("db error per-guild")
		}
		if c.f.userStats == nil || c.f.userStats.GuildStats == nil {
			return &fakeRows{cols: []string{"guild_id", "successful_meows", "failed_meows", "total_meows", "current_streak", "highest_streak", "last_meow_at", "last_failed_meow_at"}, rows: [][]driver.Value{}}, nil
		}
		var rows [][]driver.Value
		for _, gs := range c.f.userStats.GuildStats {
			rows = append(rows, []driver.Value{gs.GuildID, gs.SuccessfulMeows, gs.FailedMeows, gs.TotalMeows, gs.CurrentStreak, gs.HighestStreak, nullableTime(gs.LastMeowAt), nullableTime(gs.LastFailedMeowAt)})
		}
		return &fakeRows{cols: []string{"guild_id", "successful_meows", "failed_meows", "total_meows", "current_streak", "highest_streak", "last_meow_at", "last_failed_meow_at"}, rows: rows}, nil

	default:
		c.f.unexpected = append(c.f.unexpected, query)
		return nil, errors.New("unexpected query: " + query)
	}
}

// A real driver sends NULL as an untyped nil; a nil *time.Time fails to scan.
func nullableTime(t *time.Time) driver.Value {
	if t == nil {
		return nil
	}
	return *t
}

func nullableUser(u *db.User) []driver.Value {
	if u == nil {
		return []driver.Value{nil, nil, nil}
	}
	return []driver.Value{u.ID, u.Username, u.CreatedAt}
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

func newTestServer(t *testing.T, fake *fakeDB, sess *discordgo.Session) *Server {
	t.Helper()
	sqlDB := sql.OpenDB(fake)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		for _, q := range fake.unexpected {
			t.Errorf("unexpected query: %s", q)
		}
	})
	return &Server{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:      sqlDB,
		Session: sess,
	}
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
}

// Tests for liveness handler

func TestLiveness_DbUp_DiscordPresent(t *testing.T) {
	fake := &fakeDB{}
	sess := &discordgo.Session{}
	// We need to set the session state for discord to be healthy
	sess.State = &discordgo.State{}
	sess.State.User = &discordgo.User{ID: "user-123"}

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/liveness", nil)
	rec := httptest.NewRecorder()
	srv.livenessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "healthy" {
		t.Errorf("expected status healthy, got %s", resp.Status)
	}
	if resp.Database != "healthy" {
		t.Errorf("expected database healthy, got %s", resp.Database)
	}
	if resp.Discord != "healthy" {
		t.Errorf("expected discord healthy, got %s", resp.Discord)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

func TestLiveness_DbDown(t *testing.T) {
	fake := &fakeDB{failPing: true}
	sess := &discordgo.Session{}
	sess.State = &discordgo.State{}
	sess.State.User = &discordgo.User{ID: "user-123"}

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/liveness", nil)
	rec := httptest.NewRecorder()
	srv.livenessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "unhealthy" {
		t.Errorf("expected status unhealthy, got %s", resp.Status)
	}
	if resp.Database != "unhealthy" {
		t.Errorf("expected database unhealthy, got %s", resp.Database)
	}
	if resp.Discord != "healthy" {
		t.Errorf("expected discord healthy, got %s", resp.Discord)
	}
}

func TestLiveness_DiscordNil(t *testing.T) {
	fake := &fakeDB{}
	var sess *discordgo.Session = nil

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/liveness", nil)
	rec := httptest.NewRecorder()
	srv.livenessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "unhealthy" {
		t.Errorf("expected status unhealthy, got %s", resp.Status)
	}
	if resp.Database != "healthy" {
		t.Errorf("expected database healthy, got %s", resp.Database)
	}
	if resp.Discord != "unhealthy" {
		t.Errorf("expected discord unhealthy, got %s", resp.Discord)
	}
}

func TestLiveness_DiscordStateNil(t *testing.T) {
	fake := &fakeDB{}
	sess := &discordgo.Session{}

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/liveness", nil)
	rec := httptest.NewRecorder()
	srv.livenessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "unhealthy" {
		t.Errorf("expected status unhealthy, got %s", resp.Status)
	}
	if resp.Discord != "unhealthy" {
		t.Errorf("expected discord unhealthy, got %s", resp.Discord)
	}
}

func TestLiveness_DiscordUserNil(t *testing.T) {
	fake := &fakeDB{}
	sess := &discordgo.Session{}
	sess.State = &discordgo.State{}
	// User is nil by default

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/liveness", nil)
	rec := httptest.NewRecorder()
	srv.livenessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "unhealthy" {
		t.Errorf("expected status unhealthy, got %s", resp.Status)
	}
	if resp.Discord != "unhealthy" {
		t.Errorf("expected discord unhealthy, got %s", resp.Discord)
	}
}

func TestLiveness_DiscordUserIdEmpty(t *testing.T) {
	fake := &fakeDB{}
	sess := &discordgo.Session{}
	sess.State = &discordgo.State{}
	sess.State.User = &discordgo.User{ID: ""}

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/liveness", nil)
	rec := httptest.NewRecorder()
	srv.livenessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "unhealthy" {
		t.Errorf("expected status unhealthy, got %s", resp.Status)
	}
	if resp.Discord != "unhealthy" {
		t.Errorf("expected discord unhealthy, got %s", resp.Discord)
	}
}

// Tests for readiness handler

func TestReadiness_DbUp_DiscordPresent(t *testing.T) {
	fake := &fakeDB{}
	sess := &discordgo.Session{}
	sess.State = &discordgo.State{}
	sess.State.User = &discordgo.User{ID: "user-123"}

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/readiness", nil)
	rec := httptest.NewRecorder()
	srv.readinessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "ready" {
		t.Errorf("expected status ready, got %s", resp.Status)
	}
	if resp.Database != "ready" {
		t.Errorf("expected database ready, got %s", resp.Database)
	}
	if resp.Discord != "ready" {
		t.Errorf("expected discord ready, got %s", resp.Discord)
	}
}

func TestReadiness_DbDown(t *testing.T) {
	fake := &fakeDB{failPing: true}
	sess := &discordgo.Session{}
	sess.State = &discordgo.State{}
	sess.State.User = &discordgo.User{ID: "user-123"}

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/readiness", nil)
	rec := httptest.NewRecorder()
	srv.readinessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "not ready" {
		t.Errorf("expected status not ready, got %s", resp.Status)
	}
	if resp.Database != "not ready" {
		t.Errorf("expected database not ready, got %s", resp.Database)
	}
	if resp.Discord != "ready" {
		t.Errorf("expected discord ready, got %s", resp.Discord)
	}
}

func TestReadiness_DiscordNil(t *testing.T) {
	fake := &fakeDB{}
	var sess *discordgo.Session = nil

	srv := newTestServer(t, fake, sess)

	req := httptest.NewRequest("GET", "/readiness", nil)
	rec := httptest.NewRecorder()
	srv.readinessHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp HealthResponse
	decode(t, rec, &resp)

	if resp.Status != "not ready" {
		t.Errorf("expected status not ready, got %s", resp.Status)
	}
	if resp.Discord != "not ready" {
		t.Errorf("expected discord not ready, got %s", resp.Discord)
	}
}

// Tests for statsHandler

func TestStatsHandler_GoodResponse(t *testing.T) {
	// GetGlobalStats queries: COUNT(*) FROM guilds, COUNT(*) FROM users, COALESCE(SUM(total_meows), 0)
	fake := &fakeDB{
		totalMeows: 700,
	}

	// Add 5 guilds
	for i := 0; i < 5; i++ {
		fake.guilds = append(fake.guilds, &db.Guild{ID: string(rune('A' + i))})
	}

	// Add 100 users
	for i := 0; i < 100; i++ {
		fake.users = append(fake.users, &db.User{ID: string(rune('a' + rune(i%26)))})
	}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/stats", nil)
	rec := httptest.NewRecorder()
	srv.statsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp db.GlobalStats
	decode(t, rec, &resp)

	if resp.TotalGuilds != 5 {
		t.Errorf("expected TotalGuilds 5, got %d", resp.TotalGuilds)
	}
	if resp.TotalUsers != 100 {
		t.Errorf("expected TotalUsers 100, got %d", resp.TotalUsers)
	}
	if resp.TotalMeows != 700 {
		t.Errorf("expected TotalMeows 700, got %d", resp.TotalMeows)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

func TestStatsHandler_DbError(t *testing.T) {
	fake := &fakeDB{failGlobal: true}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/stats", nil)
	rec := httptest.NewRecorder()
	srv.statsHandler(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", rec.Code)
	}
}

// Tests for guildStatsRouter and guildStatsHandler

func TestGuildStatsRouter_GoodStats(t *testing.T) {
	now := time.Now()
	fake := &fakeDB{
		guildStats: &db.GuildStats{
			Guild:           &db.Guild{ID: "guild-123", CreatedAt: now},
			CurrentStreak:   10,
			HighScore:       100,
			TotalMeows:      500,
			SuccessfulMeows: 450,
			FailedMeows:     50,
		},
	}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/guilds/guild-123/stats", nil)
	rec := httptest.NewRecorder()
	srv.guildStatsRouter(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp db.GuildStats
	decode(t, rec, &resp)

	if resp.Guild.ID != "guild-123" {
		t.Errorf("expected Guild.ID guild-123, got %s", resp.Guild.ID)
	}
	if resp.CurrentStreak != 10 {
		t.Errorf("expected CurrentStreak 10, got %d", resp.CurrentStreak)
	}
	if resp.HighScore != 100 {
		t.Errorf("expected HighScore 100, got %d", resp.HighScore)
	}
	if resp.TotalMeows != 500 {
		t.Errorf("expected TotalMeows 500, got %d", resp.TotalMeows)
	}
	if resp.SuccessfulMeows != 450 {
		t.Errorf("expected SuccessfulMeows 450, got %d", resp.SuccessfulMeows)
	}
	if resp.FailedMeows != 50 {
		t.Errorf("expected FailedMeows 50, got %d", resp.FailedMeows)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

// Tests for userStatsRouter and userStatsHandler

func TestUserStatsRouter_GoodStats(t *testing.T) {
	now := time.Now()
	fake := &fakeDB{
		userStats: &db.UserGlobalStats{
			UserID:          "user-456",
			Username:        "TestUser",
			CreatedAt:       now,
			SuccessfulMeows: 450,
			FailedMeows:     50,
			TotalMeows:      500,
			HighestStreak:   100,
		},
	}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/users/user-456/stats", nil)
	rec := httptest.NewRecorder()
	srv.userStatsRouter(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp db.UserGlobalStats
	decode(t, rec, &resp)

	if resp.UserID != "user-456" {
		t.Errorf("expected UserID user-456, got %s", resp.UserID)
	}
	if resp.Username != "TestUser" {
		t.Errorf("expected Username TestUser, got %s", resp.Username)
	}
	if resp.SuccessfulMeows != 450 {
		t.Errorf("expected SuccessfulMeows 450, got %d", resp.SuccessfulMeows)
	}
	if resp.FailedMeows != 50 {
		t.Errorf("expected FailedMeows 50, got %d", resp.FailedMeows)
	}
	if resp.TotalMeows != 500 {
		t.Errorf("expected TotalMeows 500, got %d", resp.TotalMeows)
	}
	if resp.HighestStreak != 100 {
		t.Errorf("expected HighestStreak 100, got %d", resp.HighestStreak)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

// Tests for leaderboardHandler

func TestLeaderboardHandler_GoodResponse(t *testing.T) {
	now := time.Now()
	fake := &fakeDB{
		leaderboard: []db.LeaderboardEntry{
			{
				User:            &db.User{ID: "user-1", Username: "UserOne", CreatedAt: now},
				TotalMeows:      1000,
				SuccessfulMeows: 950,
				FailedMeows:     50,
			},
			{
				User:            &db.User{ID: "user-2", Username: "UserTwo", CreatedAt: now},
				TotalMeows:      500,
				SuccessfulMeows: 480,
				FailedMeows:     20,
			},
		},
	}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/leaderboard", nil)
	rec := httptest.NewRecorder()
	srv.leaderboardHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp []db.LeaderboardEntry
	decode(t, rec, &resp)

	if len(resp) != 2 {
		t.Errorf("expected 2 entries, got %d", len(resp))
		return
	}
	if resp[0].User.ID != "user-1" {
		t.Errorf("expected first user ID user-1, got %s", resp[0].User.ID)
	}
	if resp[0].TotalMeows != 1000 {
		t.Errorf("expected first TotalMeows 1000, got %d", resp[0].TotalMeows)
	}
	if resp[1].User.ID != "user-2" {
		t.Errorf("expected second user ID user-2, got %s", resp[1].User.ID)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

func TestLeaderboardHandler_DbError(t *testing.T) {
	fake := &fakeDB{failLeaderboard: true}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/leaderboard", nil)
	rec := httptest.NewRecorder()
	srv.leaderboardHandler(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", rec.Code)
	}
}

func TestLeaderboardHandler_Empty(t *testing.T) {
	fake := &fakeDB{leaderboard: []db.LeaderboardEntry{}}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/leaderboard", nil)
	rec := httptest.NewRecorder()
	srv.leaderboardHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp []db.LeaderboardEntry
	decode(t, rec, &resp)

	if len(resp) != 0 {
		t.Errorf("expected 0 entries, got %d", len(resp))
	}
}

// Tests for usersHandler

func TestUsersHandler_GoodResponse(t *testing.T) {
	now := time.Now()
	fake := &fakeDB{
		users: []*db.User{
			{ID: "user-1", Username: "Alice", CreatedAt: now},
			{ID: "user-2", Username: "Bob", CreatedAt: now},
		},
	}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/users", nil)
	rec := httptest.NewRecorder()
	srv.usersHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp []*db.User
	decode(t, rec, &resp)

	if len(resp) != 2 {
		t.Errorf("expected 2 users, got %d", len(resp))
		return
	}
	if resp[0].ID != "user-1" {
		t.Errorf("expected first user ID user-1, got %s", resp[0].ID)
	}
	if resp[0].Username != "Alice" {
		t.Errorf("expected first username Alice, got %s", resp[0].Username)
	}
	if resp[1].ID != "user-2" {
		t.Errorf("expected second user ID user-2, got %s", resp[1].ID)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

func TestUsersHandler_DbError(t *testing.T) {
	fake := &fakeDB{failGlobal: true}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/users", nil)
	rec := httptest.NewRecorder()
	srv.usersHandler(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", rec.Code)
	}
}

func TestUsersHandler_Empty(t *testing.T) {
	fake := &fakeDB{users: []*db.User{}}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/users", nil)
	rec := httptest.NewRecorder()
	srv.usersHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp []*db.User
	decode(t, rec, &resp)

	if len(resp) != 0 {
		t.Errorf("expected 0 users, got %d", len(resp))
	}
}

// Tests for guildsHandler

func TestGuildsHandler_GoodResponse(t *testing.T) {
	now := time.Now()
	fake := &fakeDB{
		guilds: []*db.Guild{
			{ID: "guild-1", CreatedAt: now},
			{ID: "guild-2", CreatedAt: now},
		},
	}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/guilds", nil)
	rec := httptest.NewRecorder()
	srv.guildsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp []*db.Guild
	decode(t, rec, &resp)

	if len(resp) != 2 {
		t.Errorf("expected 2 guilds, got %d", len(resp))
		return
	}
	if resp[0].ID != "guild-1" {
		t.Errorf("expected first guild ID guild-1, got %s", resp[0].ID)
	}
	if resp[1].ID != "guild-2" {
		t.Errorf("expected second guild ID guild-2, got %s", resp[1].ID)
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("expected Content-Type application/json, got %s", rec.Header().Get("Content-Type"))
	}
}

func TestGuildsHandler_DbError(t *testing.T) {
	fake := &fakeDB{failGetGuild: true}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/guilds", nil)
	rec := httptest.NewRecorder()
	srv.guildsHandler(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", rec.Code)
	}
}

func TestGuildsHandler_Empty(t *testing.T) {
	fake := &fakeDB{guilds: []*db.Guild{}}

	srv := newTestServer(t, fake, nil)

	req := httptest.NewRequest("GET", "/guilds", nil)
	rec := httptest.NewRecorder()
	srv.guildsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	var resp []*db.Guild
	decode(t, rec, &resp)

	if len(resp) != 0 {
		t.Errorf("expected 0 guilds, got %d", len(resp))
	}
}

func TestQueriesUseTheRequestedID(t *testing.T) {
	tests := []struct {
		name, path string
		fake       *fakeDB
		route      func(*Server) http.HandlerFunc
		want       driver.Value
		queries    int
	}{
		{"guild", "/guilds/guild-42/stats", &fakeDB{guildStats: &db.GuildStats{Guild: &db.Guild{}}}, func(s *Server) http.HandlerFunc { return s.guildStatsRouter }, "guild-42", 1},
		{"user", "/users/user-42/stats", &fakeDB{userStats: &db.UserGlobalStats{}}, func(s *Server) http.HandlerFunc { return s.userStatsRouter }, "user-42", 2},
		{"leaderboard limit", "/leaderboard", &fakeDB{}, func(s *Server) http.HandlerFunc { return s.leaderboardHandler }, int64(10), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestServer(t, tt.fake, nil)
			rec := httptest.NewRecorder()
			tt.route(srv)(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
			}
			if len(tt.fake.args) != tt.queries {
				t.Errorf("got %d queries, want %d", len(tt.fake.args), tt.queries)
			}
			for i, args := range tt.fake.args {
				if len(args) != 1 || args[0].Value != tt.want {
					t.Errorf("query %d arguments = %v, want [%v]", i+1, args, tt.want)
				}
			}
		})
	}
}

func TestUserStatsRouter_IncludesPerGuildStats(t *testing.T) {
	fake := &fakeDB{userStats: &db.UserGlobalStats{GuildStats: []db.UserGuildStats{{GuildID: "guild-42", TotalMeows: 7}}}}
	srv := newTestServer(t, fake, nil)
	rec := httptest.NewRecorder()

	srv.userStatsRouter(rec, httptest.NewRequest(http.MethodGet, "/users/user-42/stats", nil))

	var got db.UserGlobalStats
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	if len(got.GuildStats) != 1 || got.GuildStats[0].GuildID != "guild-42" || got.GuildStats[0].TotalMeows != 7 {
		t.Errorf("guild stats = %+v, want guild-42 with 7 meows", got.GuildStats)
	}
}

func TestErrorBodyHidesTheDatabaseError(t *testing.T) {
	srv := newTestServer(t, &fakeDB{failLeaderboard: true}, nil)
	rec := httptest.NewRecorder()

	srv.leaderboardHandler(rec, httptest.NewRequest(http.MethodGet, "/leaderboard", nil))

	if got, want := strings.TrimSpace(rec.Body.String()), `{"error":"internal error"}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestStatsRoutersRejectOtherPaths(t *testing.T) {
	// Both records exist, so a path that is wrongly accepted answers 200.
	fake := &fakeDB{
		guildStats: &db.GuildStats{Guild: &db.Guild{ID: "guild-42"}},
		userStats:  &db.UserGlobalStats{UserID: "user-42"},
	}
	srv := newTestServer(t, fake, nil)
	tests := []struct {
		path  string
		route http.HandlerFunc
	}{
		{"/guilds/stats", srv.guildStatsRouter},
		{"/guilds/guild-42/leaderboard", srv.guildStatsRouter},
		{"/guilds/guild-42/stats/extra", srv.guildStatsRouter},
		{"/servers/guild-42/stats", srv.guildStatsRouter},
		{"/users/stats", srv.userStatsRouter},
		{"/users/user-42/sessions", srv.userStatsRouter},
		{"/users/user-42/stats/extra", srv.userStatsRouter},
		{"/members/user-42/stats", srv.userStatsRouter},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.route(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404", rec.Code)
			}
		})
	}
}

func TestStatsForAnUnknownIDAreNotFound(t *testing.T) {
	srv := newTestServer(t, &fakeDB{}, nil)
	for _, tt := range []struct {
		path, body string
		route      http.HandlerFunc
	}{
		{"/guilds/unknown/stats", `{"error":"guild not found"}`, srv.guildStatsRouter},
		{"/users/unknown/stats", `{"error":"user not found"}`, srv.userStatsRouter},
	} {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.route(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.body {
				t.Errorf("body = %s, want %s", got, tt.body)
			}
		})
	}
}

func TestStatsLookupFailureIsAServerError(t *testing.T) {
	srv := newTestServer(t, &fakeDB{failGetGuild: true, failGetUser: true}, nil)
	for path, route := range map[string]http.HandlerFunc{
		"/guilds/guild-42/stats": srv.guildStatsRouter,
		"/users/user-42/stats":   srv.userStatsRouter,
	} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			route(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500", rec.Code)
			}
			if got, want := strings.TrimSpace(rec.Body.String()), `{"error":"internal error"}`; got != want {
				t.Errorf("body = %s, want %s", got, want)
			}
		})
	}
}

func TestGuildStatsRouter_LastAndHighScoreUsers(t *testing.T) {
	alice := &db.User{ID: "user-1", Username: "alice"}
	bob := &db.User{ID: "user-2", Username: "bob"}
	tests := []struct {
		name       string
		last, high *db.User
	}{
		{"both", alice, bob},
		{"no last user", nil, bob},
		{"no high score user", alice, nil},
	}
	id := func(u *db.User) string {
		if u == nil {
			return "none"
		}
		return u.ID + "/" + u.Username
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeDB{guildStats: &db.GuildStats{Guild: &db.Guild{ID: "guild-42"}, LastUser: tt.last, HighScoreUser: tt.high}}
			rec := httptest.NewRecorder()
			newTestServer(t, fake, nil).guildStatsRouter(rec, httptest.NewRequest(http.MethodGet, "/guilds/guild-42/stats", nil))

			var got db.GuildStats
			decode(t, rec, &got)
			if id(got.LastUser) != id(tt.last) || id(got.HighScoreUser) != id(tt.high) {
				t.Errorf("last = %s, high = %s; want %s, %s", id(got.LastUser), id(got.HighScoreUser), id(tt.last), id(tt.high))
			}
		})
	}
}

func TestUserStatsRouter_StillAnswersWithoutPerGuildStats(t *testing.T) {
	fake := &fakeDB{
		userStats:    &db.UserGlobalStats{UserID: "user-42", TotalMeows: 7, GuildStats: []db.UserGuildStats{{GuildID: "guild-42"}}},
		failPerGuild: true,
	}
	rec := httptest.NewRecorder()
	newTestServer(t, fake, nil).userStatsRouter(rec, httptest.NewRequest(http.MethodGet, "/users/user-42/stats", nil))

	var got db.UserGlobalStats
	decode(t, rec, &got)
	if rec.Code != http.StatusOK || got.TotalMeows != 7 || len(got.GuildStats) != 0 {
		t.Errorf("status %d, stats %+v; want 200, 7 meows and no guild stats", rec.Code, got)
	}
}
