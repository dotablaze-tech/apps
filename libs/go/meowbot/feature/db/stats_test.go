package db

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestUpsertGuildChannel(t *testing.T) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func(mockDB *sql.DB) {
		err := mockDB.Close()
		if err != nil {

		}
	}(mockDB)

	// Expect an exec with the right SQL and args
	mock.ExpectExec(regexp.QuoteMeta(`
        INSERT INTO guild_channels (guild_id, channel_id)
        VALUES ($1, $2)
        ON CONFLICT (guild_id) DO UPDATE SET
            channel_id = EXCLUDED.channel_id;
    `)).
		WithArgs("guild-123", "chan-456").
		WillReturnResult(sqlmock.NewResult(1, 1))

	err = UpsertGuildChannel(context.Background(), mockDB, "guild-123", "chan-456")
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetChannelForGuild_NoRow(t *testing.T) {
	mockDB, mock, _ := sqlmock.New()
	defer func(mockDB *sql.DB) {
		err := mockDB.Close()
		if err != nil {

		}
	}(mockDB)

	// Simulate no row
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT channel_id FROM guild_channels WHERE guild_id = $1;`)).
		WithArgs("guild-foo").
		WillReturnError(sql.ErrNoRows)

	cid, err := GetChannelForGuild(context.Background(), mockDB, "guild-foo")
	require.NoError(t, err)
	require.Equal(t, "", cid)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetChannelForGuild_Found(t *testing.T) {
	mockDB, mock, _ := sqlmock.New()
	defer func(mockDB *sql.DB) {
		err := mockDB.Close()
		if err != nil {

		}
	}(mockDB)

	rows := sqlmock.NewRows([]string{"channel_id"}).AddRow("chan-789")
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT channel_id FROM guild_channels WHERE guild_id = $1;`)).
		WithArgs("guild-foo").
		WillReturnRows(rows)

	cid, err := GetChannelForGuild(context.Background(), mockDB, "guild-foo")
	require.NoError(t, err)
	require.Equal(t, "chan-789", cid)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestListQueriesReportIterationErrors(t *testing.T) {
	lost := errors.New("connection lost")
	now := time.Now()
	for name, tc := range map[string]struct {
		query string
		rows  *sqlmock.Rows
		call  func(context.Context, *sql.DB) (int, error)
	}{
		"all users": {
			query: `FROM users`,
			rows:  sqlmock.NewRows([]string{"id", "username", "created_at"}).AddRow("u1", "ada", now).AddRow("u2", "bo", now),
			call: func(ctx context.Context, conn *sql.DB) (int, error) {
				users, err := GetAllUsers(ctx, conn)
				return len(users), err
			},
		},
		"a user's guilds": {
			query: `FROM user_guild_stats`,
			rows: sqlmock.NewRows([]string{"guild_id", "successful_meows", "failed_meows", "total_meows",
				"current_streak", "highest_streak", "last_meow_at", "last_failed_meow_at"}).
				AddRow("g1", 1, 0, 1, 1, 1, nil, nil).AddRow("g2", 1, 0, 1, 1, 1, nil, nil),
			call: func(ctx context.Context, conn *sql.DB) (int, error) {
				stats, err := GetUserPerGuildStats(ctx, conn, "u1")
				return len(stats), err
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			mockDB, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = mockDB.Close() }()
			mock.ExpectQuery(tc.query).WillReturnRows(tc.rows.RowError(1, lost))

			got, err := tc.call(context.Background(), mockDB)

			require.ErrorIs(t, err, lost)
			require.Zero(t, got)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestGetLeaderboardRefusesUnknownMetrics(t *testing.T) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = mockDB.Close() }()

	// No query is expected, so sending one fails with a different error.
	for _, metric := range []string{"", "highest_streak", "Total_Meows", "total_meows) AS value, (SELECT 1"} {
		entries, total, err := GetLeaderboard(context.Background(), mockDB, nil, metric, 5, 0)
		require.ErrorContains(t, err, "invalid leaderboard metric", "metric %q", metric)
		require.Empty(t, entries)
		require.Zero(t, total)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetUserStatsAcrossGuilds(t *testing.T) {
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = mockDB.Close() }()
	meow := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	failed := meow.Add(time.Hour)

	// Rows are read by position, so the order of the whole select list matters.
	mock.ExpectQuery(`SELECT '' AS guild_id, user_id, ` +
		`COALESCE\(SUM\(successful_meows\),0\) AS successful_meows, ` +
		`COALESCE\(SUM\(failed_meows\),0\) AS failed_meows, ` +
		`COALESCE\(SUM\(total_meows\),0\) AS total_meows, ` +
		`COALESCE\(MAX\(current_streak\),0\) AS current_streak, ` +
		`COALESCE\(MAX\(highest_streak\),0\) AS highest_streak, ` +
		`MAX\(last_meow_at\) AS last_meow_at, MAX\(last_failed_meow_at\) AS last_failed_meow_at ` +
		`FROM user_guild_stats WHERE user_id = \$1 GROUP BY user_id`).
		WithArgs("u1").
		WillReturnRows(sqlmock.NewRows(make([]string, 9)).AddRow("", "u1", 7, 2, 9, 3, 5, meow, failed))

	got, err := GetUserStats(context.Background(), mockDB, nil, "u1")
	require.NoError(t, err)
	require.Equal(t, UserGuildStats{UserID: "u1", SuccessfulMeows: 7, FailedMeows: 2, TotalMeows: 9,
		CurrentStreak: 3, HighestStreak: 5, LastMeowAt: &meow, LastFailedMeowAt: &failed}, got)
	require.NoError(t, mock.ExpectationsWereMet())
}
