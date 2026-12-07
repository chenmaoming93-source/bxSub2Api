package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type externalGroupUserUsageRepository struct {
	db *sql.DB
}

func NewExternalGroupUserUsageRepository(db *sql.DB) service.ExternalGroupUserUsageReader {
	if db == nil {
		return nil
	}
	return &externalGroupUserUsageRepository{db: db}
}

func (r *externalGroupUserUsageRepository) QueryGroupUserUsage(ctx context.Context, input service.ExternalGroupUserUsageQueryInput) (service.ExternalGroupUserUsageQueryResult, error) {
	if r == nil || r.db == nil {
		return service.ExternalGroupUserUsageQueryResult{}, fmt.Errorf("group user usage database is unavailable")
	}
	if input.GroupID <= 0 || !input.Start.Before(input.End) || input.Page < 1 || input.PageSize < 1 {
		return service.ExternalGroupUserUsageQueryResult{}, fmt.Errorf("invalid group user usage query")
	}

	var summary service.ExternalGroupUserUsageSummary
	if err := r.db.QueryRowContext(ctx, `
SELECT
  COUNT(DISTINCT ul.user_id),
  COUNT(*),
  COALESCE(SUM(ul.input_tokens), 0),
  COALESCE(SUM(ul.output_tokens), 0),
  COALESCE(SUM(ul.cache_creation_tokens), 0),
  COALESCE(SUM(ul.cache_read_tokens), 0),
  COALESCE(SUM(ul.input_tokens + ul.output_tokens + ul.cache_creation_tokens + ul.cache_read_tokens), 0)
FROM usage_logs ul
WHERE ul.group_id = ?/*1*/
  AND ul.created_at >= ?/*2*/
  AND ul.created_at < ?/*3*/
  AND ul.actual_cost > 0`,
		input.GroupID, input.Start, input.End,
	).Scan(
		&summary.UserCount,
		&summary.RequestCount,
		&summary.InputTokens,
		&summary.OutputTokens,
		&summary.CacheCreationTokens,
		&summary.CacheReadTokens,
		&summary.TotalTokens,
	); err != nil {
		return service.ExternalGroupUserUsageQueryResult{}, fmt.Errorf("query group user usage summary: %w", err)
	}

	offset := int64(input.Page-1) * int64(input.PageSize)
	rows, err := r.db.QueryContext(ctx, `
SELECT
  ul.user_id,
  COALESCE(u.username, ''),
  COALESCE(u.email, ''),
  COUNT(*) AS request_count,
  COALESCE(SUM(ul.input_tokens), 0),
  COALESCE(SUM(ul.output_tokens), 0),
  COALESCE(SUM(ul.cache_creation_tokens), 0),
  COALESCE(SUM(ul.cache_read_tokens), 0),
  COALESCE(SUM(ul.input_tokens + ul.output_tokens + ul.cache_creation_tokens + ul.cache_read_tokens), 0),
  MIN(ul.created_at),
  MAX(ul.created_at)
FROM usage_logs ul
LEFT JOIN users u ON u.id = ul.user_id
WHERE ul.group_id = ?/*1*/
  AND ul.created_at >= ?/*2*/
  AND ul.created_at < ?/*3*/
  AND ul.actual_cost > 0
GROUP BY ul.user_id, u.username, u.email
ORDER BY SUM(ul.input_tokens + ul.output_tokens + ul.cache_creation_tokens + ul.cache_read_tokens) DESC, ul.user_id ASC
LIMIT ?/*4*/ OFFSET ?/*5*/`,
		input.GroupID, input.Start, input.End, input.PageSize, offset,
	)
	if err != nil {
		return service.ExternalGroupUserUsageQueryResult{}, fmt.Errorf("query group user usage rows: %w", err)
	}
	defer rows.Close()

	users := make([]service.ExternalGroupUserUsageUser, 0)
	for rows.Next() {
		var user service.ExternalGroupUserUsageUser
		if err := rows.Scan(
			&user.UserID,
			&user.Username,
			&user.Email,
			&user.RequestCount,
			&user.InputTokens,
			&user.OutputTokens,
			&user.CacheCreationTokens,
			&user.CacheReadTokens,
			&user.TotalTokens,
			&user.FirstRequestAt,
			&user.LastRequestAt,
		); err != nil {
			return service.ExternalGroupUserUsageQueryResult{}, fmt.Errorf("scan group user usage rows: %w", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return service.ExternalGroupUserUsageQueryResult{}, fmt.Errorf("iterate group user usage rows: %w", err)
	}
	return service.ExternalGroupUserUsageQueryResult{Summary: summary, Users: users}, nil
}
