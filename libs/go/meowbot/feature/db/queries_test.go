package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

// These tests fix which statement is sent and how its rows are read. Only a
// real Postgres can judge what the SQL means: the ON CONFLICT updates,
// GREATEST, RANK() OVER, grouping by u.id alone, and the types SUM returns.
// The reads behind the HTTP API are exercised by the api package.

var (
	errDown = errors.New("connection refused")
	ctx     = context.Background()
	joined  = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
)

func newMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, mock.ExpectationsWereMet())
		_ = conn.Close()
	})
	return conn, mock
}

func oneRow(values ...driver.Value) *sqlmock.Rows {
	return sqlmock.NewRows(make([]string, len(values))).AddRow(values...)
}

func TestWrites(t *testing.T) {
	bo, cy := "bo", "cy"
	for name, tc := range map[string]struct {
		query string
		args  []driver.Value
		call  func(*sql.DB) error
	}{
		"user": {
			`INSERT INTO users \(id, username\) .* SET username = EXCLUDED.username`,
			[]driver.Value{"u1", "ada"},
			func(c *sql.DB) error { return UpsertUser(ctx, c, User{ID: "u1", Username: "ada"}) },
		},
		"guild": {
			`INSERT INTO guilds \(id\) .* DO NOTHING`,
			[]driver.Value{"g1"},
			func(c *sql.DB) error { return UpsertGuild(ctx, c, Guild{ID: "g1"}) },
		},
		"good meow": {
			`INSERT INTO user_guild_stats \(guild_id, user_id, successful_meows, .*current_streak = user_guild_stats.current_streak \+ 1`,
			[]driver.Value{"g1", "u1", joined},
			func(c *sql.DB) error { return IncrementMeow(ctx, c, "g1", "u1", true, joined) },
		},
		"failed meow": {
			`INSERT INTO user_guild_stats \(guild_id, user_id, failed_meows, .*current_streak = 0`,
			[]driver.Value{"g1", "u1", joined},
			func(c *sql.DB) error { return IncrementMeow(ctx, c, "g1", "u1", false, joined) },
		},
		"streak": {
			`INSERT INTO guild_streaks \(guild_id, meow_count, last_user_id, high_score, high_score_user_id\)`,
			[]driver.Value{"g1", 3, "bo", 9, "cy"},
			func(c *sql.DB) error {
				return UpsertGuildStreak(ctx, c, GuildStreak{GuildID: "g1", MeowCount: 3, LastUserID: &bo, HighScore: 9, HighScoreUserID: &cy})
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			conn, mock := newMock(t)
			mock.ExpectExec(tc.query).WithArgs(tc.args...).WillReturnResult(sqlmock.NewResult(0, 1))
			require.NoError(t, tc.call(conn))

			mock.ExpectExec(tc.query).WithArgs(tc.args...).WillReturnError(errDown)
			require.ErrorIs(t, tc.call(conn), errDown)
		})
	}
}

func TestGetGuildStreak(t *testing.T) {
	conn, mock := newMock(t)
	const query = `FROM guild_streaks WHERE guild_id = \$1`

	mock.ExpectQuery(query).WithArgs("g1").WillReturnRows(oneRow("g1", 3, "bo", 9, nil))
	got, err := GetGuildStreak(ctx, conn, "g1")
	require.NoError(t, err)
	bo := "bo"
	require.Equal(t, &GuildStreak{GuildID: "g1", MeowCount: 3, LastUserID: &bo, HighScore: 9}, got)

	// The state package tells a new guild from a failed read by this error.
	mock.ExpectQuery(query).WithArgs("g2").WillReturnError(sql.ErrNoRows)
	_, err = GetGuildStreak(ctx, conn, "g2")
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestGetUserStats(t *testing.T) {
	conn, mock := newMock(t)
	guild := "g1"
	const perGuild = `FROM user_guild_stats WHERE guild_id = \$1 AND user_id = \$2`
	const global = `SUM\(total_meows\).* FROM user_guild_stats WHERE user_id = \$1 GROUP BY user_id`

	mock.ExpectQuery(perGuild).WithArgs("g1", "u1").
		WillReturnRows(oneRow("g1", "u1", 7, 2, 9, 3, 5, joined, nil))
	got, err := GetUserStats(ctx, conn, &guild, "u1")
	require.NoError(t, err)
	require.Equal(t, UserGuildStats{GuildID: "g1", UserID: "u1", SuccessfulMeows: 7, FailedMeows: 2,
		TotalMeows: 9, CurrentStreak: 3, HighestStreak: 5, LastMeowAt: &joined}, got)

	mock.ExpectQuery(perGuild).WithArgs("g1", "new").WillReturnError(sql.ErrNoRows)
	got, err = GetUserStats(ctx, conn, &guild, "new")
	require.NoError(t, err)
	require.Equal(t, UserGuildStats{GuildID: "g1", UserID: "new"}, got)

	mock.ExpectQuery(global).WithArgs("new").WillReturnError(sql.ErrNoRows)
	_, err = GetUserStats(ctx, conn, nil, "new")
	require.ErrorIs(t, err, sql.ErrNoRows)

	mock.ExpectQuery(perGuild).WithArgs("g1", "u1").WillReturnError(errDown)
	_, err = GetUserStats(ctx, conn, &guild, "u1")
	require.ErrorIs(t, err, errDown)
}

func TestGetLeaderboard(t *testing.T) {
	guild := "g1"
	user := &User{ID: "u1", Username: "ada", CreatedAt: joined}
	for metric, want := range map[string]LeaderboardEntry{
		"total_meows":      {User: user, TotalMeows: 9},
		"successful_meows": {User: user, SuccessfulMeows: 9},
		"failed_meows":     {User: user, FailedMeows: 9},
	} {
		t.Run(metric, func(t *testing.T) {
			conn, mock := newMock(t)

			mock.ExpectQuery(`SUM\(ugs.` + metric + `\) .* WHERE ugs.guild_id = \$1 .* ORDER BY value DESC LIMIT 5 OFFSET 10`).
				WithArgs("g1").WillReturnRows(oneRow("u1", "ada", joined, 9))
			mock.ExpectQuery(`SELECT COUNT\(\*\) .* WHERE ugs.guild_id = \$1`).
				WithArgs("g1").WillReturnRows(oneRow(12))
			entries, total, err := GetLeaderboard(ctx, conn, &guild, metric, 5, 10)

			require.NoError(t, err)
			require.Equal(t, []LeaderboardEntry{want}, entries)
			require.Equal(t, 12, total)
		})
	}

	t.Run("global", func(t *testing.T) {
		conn, mock := newMock(t)
		mock.ExpectQuery(`ON u.id = ugs.user_id GROUP BY u.id ORDER BY value DESC LIMIT 5 OFFSET 0`).
			WithArgs().WillReturnRows(sqlmock.NewRows([]string{"id", "username", "created_at", "value"}))
		mock.ExpectQuery(`FROM user_guild_stats ugs GROUP BY ugs.user_id`).WithArgs().WillReturnRows(oneRow(0))
		entries, total, err := GetLeaderboard(ctx, conn, nil, "total_meows", 5, 0)
		require.NoError(t, err)
		require.Empty(t, entries)
		require.Zero(t, total)
	})

	t.Run("errors", func(t *testing.T) {
		conn, mock := newMock(t)
		call := func() error {
			_, _, err := GetLeaderboard(ctx, conn, nil, "total_meows", 5, 0)
			return err
		}
		row := func() *sqlmock.Rows { return oneRow("u1", "ada", joined, 9) }

		mock.ExpectQuery(`AS value`).WillReturnError(errDown)
		require.ErrorIs(t, call(), errDown)

		mock.ExpectQuery(`AS value`).WillReturnRows(row().RowError(0, errDown))
		require.ErrorIs(t, call(), errDown)

		mock.ExpectQuery(`AS value`).WillReturnRows(row())
		mock.ExpectQuery(`SELECT COUNT`).WillReturnError(errDown)
		require.ErrorIs(t, call(), errDown)
	})
}

func TestGetUserRank(t *testing.T) {
	conn, mock := newMock(t)
	guild := "g1"

	mock.ExpectQuery(`ORDER BY failed_meows DESC.* WHERE guild_id = \$1 \) ranked WHERE user_id = \$2`).
		WithArgs("g1", "u1").WillReturnRows(oneRow(4))
	rank, err := GetUserRank(ctx, conn, "u1", &guild, "failed_meows")
	require.NoError(t, err)
	require.Equal(t, 4, rank)

	mock.ExpectQuery(`ORDER BY SUM\(total_meows\) DESC.* GROUP BY user_id \) ranked WHERE user_id = \$1`).
		WithArgs("u1").WillReturnError(sql.ErrNoRows)
	_, err = GetUserRank(ctx, conn, "u1", nil, "total_meows")
	require.ErrorIs(t, err, sql.ErrNoRows)

	// The column is spliced into the SQL, so anything else must never be sent.
	_, err = GetUserRank(ctx, conn, "u1", &guild, "total_meows; DROP TABLE users")
	require.ErrorContains(t, err, "invalid column name")
}
