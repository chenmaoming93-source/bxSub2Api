package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/tokenstat"
)

const tokenQuotaAlertColumns = `a.id, a.event_id, a.user_id, COALESCE(u.email, ''),
a.rule_id, a.rule_name, a.projection_id, a.metric_code, a.rule_mode,
a.period_type, a.period_start, a.period_end, a.quota_limit, a.quota_used,
a.quota_remaining, a.remaining_percent, a.threshold_percent, a.dimension_json,
a.alert_status, COALESCE(a.active_key, ''), a.claimed_at, a.expires_at, a.created_at,
a.resolved_at, a.expired_at`

type tokenQuotaAlertRepository struct {
	db *sql.DB
}

func NewTokenQuotaAlertRepository(db *sql.DB) *tokenQuotaAlertRepository {
	return &tokenQuotaAlertRepository{db: db}
}

func (r *tokenQuotaAlertRepository) InsertIfNoActive(ctx context.Context, alert service.TokenQuotaAlert) (bool, error) {
	if r == nil || r.db == nil {
		return false, fmt.Errorf("quota alert database unavailable")
	}
	dimensions, err := json.Marshal(alert.Dimensions)
	if err != nil {
		return false, fmt.Errorf("marshal alert dimensions: %w", err)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	now := alert.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if err := expireClaimedByKey(ctx, tx, alert.ActiveKey, now); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
INSERT INTO token_quota_alerts (
  event_id, user_id, rule_id, rule_name, projection_id, metric_code, rule_mode,
  period_type, period_start, period_end, quota_limit, quota_used, quota_remaining,
  remaining_percent, threshold_percent, dimension_json, alert_status, active_key, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		alert.EventID, alert.UserID, alert.RuleID, alert.RuleName, alert.ProjectionID,
		alert.MetricCode, alert.RuleMode, alert.PeriodType, alert.PeriodStart, alert.PeriodEnd,
		alert.QuotaLimit, alert.QuotaUsed, alert.QuotaRemaining, alert.RemainingPercent,
		alert.ThresholdPercent, string(dimensions), service.TokenQuotaAlertStatusPending,
		alert.ActiveKey, now,
	)
	if err != nil {
		if isUniqueConstraintViolation(err) {
			return false, nil
		}
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return affected == 1, nil
}

func (r *tokenQuotaAlertRepository) ClaimPending(
	ctx context.Context,
	limit int,
	claimedTTL time.Duration,
	now time.Time,
) ([]service.TokenQuotaAlert, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("quota alert database unavailable")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := expireAllClaimed(ctx, tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
SELECT id
FROM token_quota_alerts
WHERE alert_status = ?
ORDER BY created_at ASC, id ASC
LIMIT ?
FOR UPDATE SKIP LOCKED`, service.TokenQuotaAlertStatusPending, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, limit)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return []service.TokenQuotaAlert{}, nil
	}

	args := appendInt64Args([]any{
		service.TokenQuotaAlertStatusClaimed, now, now.Add(claimedTTL),
		service.TokenQuotaAlertStatusPending,
	}, ids)
	result, err := tx.ExecContext(ctx, `
UPDATE token_quota_alerts
SET alert_status = ?, claimed_at = ?, expires_at = ?
WHERE alert_status = ? AND id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != int64(len(ids)) {
		return nil, fmt.Errorf("claim quota alerts changed %d rows, expected %d", affected, len(ids))
	}

	queryArgs := appendInt64Args(nil, ids)
	query := `SELECT ` + tokenQuotaAlertColumns + `
FROM token_quota_alerts AS a
LEFT JOIN users AS u ON u.id = a.user_id
WHERE a.id IN (` + placeholders(len(ids)) + `)
ORDER BY a.created_at ASC, a.id ASC`
	claimed, err := queryTokenQuotaAlerts(ctx, tx, query, queryArgs...)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return claimed, nil
}

func (r *tokenQuotaAlertRepository) ResolveActive(
	ctx context.Context,
	userID int64,
	ruleIDs []int64,
	periodType tokenstat.PeriodType,
	periodStart time.Time,
	now time.Time,
) error {
	if r == nil || r.db == nil || userID <= 0 || len(ruleIDs) == 0 {
		return nil
	}
	args := appendInt64Args([]any{
		service.TokenQuotaAlertStatusResolved, now, userID, string(periodType), periodStart,
		service.TokenQuotaAlertStatusPending, service.TokenQuotaAlertStatusClaimed,
	}, ruleIDs)
	_, err := r.db.ExecContext(ctx, `
UPDATE token_quota_alerts
SET alert_status = ?, active_key = NULL, resolved_at = ?
WHERE user_id = ? AND period_type = ? AND period_start = ?
  AND alert_status IN (?, ?)
  AND rule_id IN (`+placeholders(len(ruleIDs))+`)`, args...)
	return err
}

func expireClaimedByKey(ctx context.Context, tx *sql.Tx, activeKey string, now time.Time) error {
	if strings.TrimSpace(activeKey) == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
UPDATE token_quota_alerts
SET alert_status = ?, active_key = NULL, expired_at = ?
WHERE active_key = ? AND alert_status = ? AND expires_at IS NOT NULL AND expires_at <= ?`,
		service.TokenQuotaAlertStatusExpired, now, activeKey,
		service.TokenQuotaAlertStatusClaimed, now,
	)
	return err
}

func expireAllClaimed(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
UPDATE token_quota_alerts
SET alert_status = ?, active_key = NULL, expired_at = ?
WHERE alert_status = ? AND expires_at IS NOT NULL AND expires_at <= ?`,
		service.TokenQuotaAlertStatusExpired, now,
		service.TokenQuotaAlertStatusClaimed, now,
	)
	return err
}

type tokenQuotaAlertQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func queryTokenQuotaAlerts(ctx context.Context, q tokenQuotaAlertQueryer, query string, args ...any) ([]service.TokenQuotaAlert, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	alerts := make([]service.TokenQuotaAlert, 0)
	for rows.Next() {
		var alert service.TokenQuotaAlert
		var dimensions sql.NullString
		var claimedAt, expiresAt, resolvedAt, expiredAt sql.NullTime
		if err := rows.Scan(
			&alert.ID, &alert.EventID, &alert.UserID, &alert.UserEmail, &alert.RuleID, &alert.RuleName,
			&alert.ProjectionID, &alert.MetricCode, &alert.RuleMode, &alert.PeriodType,
			&alert.PeriodStart, &alert.PeriodEnd, &alert.QuotaLimit, &alert.QuotaUsed,
			&alert.QuotaRemaining, &alert.RemainingPercent, &alert.ThresholdPercent,
			&dimensions, &alert.Status, &alert.ActiveKey, &claimedAt, &expiresAt,
			&alert.CreatedAt, &resolvedAt, &expiredAt,
		); err != nil {
			return nil, err
		}
		alert.Dimensions = make(map[string]any)
		if dimensions.Valid && strings.TrimSpace(dimensions.String) != "" {
			if err := json.Unmarshal([]byte(dimensions.String), &alert.Dimensions); err != nil {
				return nil, fmt.Errorf("parse alert dimensions: %w", err)
			}
		}
		alert.ClaimedAt = nullableTime(claimedAt)
		alert.ExpiresAt = nullableTime(expiresAt)
		alert.ResolvedAt = nullableTime(resolvedAt)
		alert.ExpiredAt = nullableTime(expiredAt)
		alerts = append(alerts, alert)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return alerts, nil
}

func nullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time
	return &t
}
