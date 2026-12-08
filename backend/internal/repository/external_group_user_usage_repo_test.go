package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestExternalGroupUserUsageRepositoryAggregatesAndPaginates(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	location := time.FixedZone("CST", 8*60*60)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, location)
	end := time.Date(2026, 12, 8, 0, 0, 0, 0, location)
	first := start.Add(8 * time.Hour)
	last := end.Add(-time.Hour)

	mock.ExpectQuery(`(?s)SELECT\s+COUNT\(DISTINCT ul\.user_id\),.*AND ul\.created_at < \?/\*3\*/`).
		WithArgs(int64(2), start, end).
		WillReturnRows(sqlmock.NewRows([]string{
			"user_count", "request_count", "input_tokens", "output_tokens",
			"cache_creation_tokens", "cache_read_tokens", "total_tokens",
		}).AddRow(int64(2), int64(5), int64(120), int64(30), int64(10), int64(20), int64(180)))

	mock.ExpectQuery(`(?s)SELECT\s+ul\.user_id,.*AND ul\.created_at < \?/\*3\*/.*GROUP BY ul\.user_id`).
		WithArgs(int64(2), start, end, 1, int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{
			"user_id", "username", "email", "request_count",
			"input_tokens", "output_tokens", "cache_creation_tokens", "cache_read_tokens",
			"total_tokens", "first_request_at", "last_request_at",
		}).AddRow(int64(1), "alice", "alice@example.com", int64(3), int64(100), int64(25), int64(10), int64(15), int64(150), first, last))

	repo := NewExternalGroupUserUsageRepository(db)
	got, err := repo.QueryGroupUserUsage(context.Background(), service.ExternalGroupUserUsageQueryInput{
		GroupID: 2, Start: start, End: end, Page: 2, PageSize: 1,
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), got.Summary.UserCount)
	require.Equal(t, int64(5), got.Summary.RequestCount)
	require.Equal(t, int64(180), got.Summary.TotalTokens)
	require.Len(t, got.Users, 1)
	require.Equal(t, "alice", got.Users[0].Username)
	require.Equal(t, int64(150), got.Users[0].TotalTokens)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestExternalGroupUserUsageRepositoryRejectsInvalidInput(t *testing.T) {
	db, _, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := NewExternalGroupUserUsageRepository(db)
	_, err = repo.QueryGroupUserUsage(context.Background(), service.ExternalGroupUserUsageQueryInput{})
	require.Error(t, err)
}
