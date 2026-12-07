package repository

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/service/tokenstat"
	"github.com/stretchr/testify/require"
)

func newTokenQuotaAlertRepositoryTest(t *testing.T) (*tokenQuotaAlertRepository, sqlmock.Sqlmock, *sql.DB) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return NewTokenQuotaAlertRepository(db), mock, db
}

func tokenQuotaAlertFixture() service.TokenQuotaAlert {
	start := time.Date(2026, 11, 30, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	return service.TokenQuotaAlert{
		EventID: "event-1", UserID: 42, RuleID: 18, RuleName: "daily-user",
		ProjectionID: 7, MetricCode: "total_tokens", RuleMode: "ENFORCE",
		PeriodType: "D", PeriodStart: start, PeriodEnd: start.Add(24 * time.Hour),
		QuotaLimit: 1000, QuotaUsed: 850, QuotaRemaining: 150,
		RemainingPercent: 15, ThresholdPercent: 20,
		Dimensions: map[string]any{"user_id": float64(42), "group_id": float64(7)},
		Status:     service.TokenQuotaAlertStatusPending,
		ActiveKey:  "18:D:1764432000",
		CreatedAt:  time.Date(2026, 11, 30, 10, 20, 0, 0, time.UTC),
	}
}

func TestTokenQuotaAlertRepositoryInsertsOnlyOneActiveAlert(t *testing.T) {
	repository, mock, _ := newTokenQuotaAlertRepositoryTest(t)
	alert := tokenQuotaAlertFixture()

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE token_quota_alerts").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO token_quota_alerts").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	inserted, err := repository.InsertIfNoActive(context.Background(), alert)
	require.NoError(t, err)
	require.True(t, inserted)

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE token_quota_alerts").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO token_quota_alerts").
		WillReturnError(errors.New("Duplicate entry for key uk_token_quota_alert_active"))
	mock.ExpectRollback()
	inserted, err = repository.InsertIfNoActive(context.Background(), alert)
	require.NoError(t, err)
	require.False(t, inserted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTokenQuotaAlertRepositoryClaimsPendingOnce(t *testing.T) {
	repository, mock, _ := newTokenQuotaAlertRepositoryTest(t)
	now := time.Date(2026, 11, 30, 10, 30, 0, 0, time.UTC)
	ttl := 30 * time.Minute

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE token_quota_alerts").
		WithArgs(service.TokenQuotaAlertStatusExpired, now, service.TokenQuotaAlertStatusClaimed, now).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id\nFROM token_quota_alerts")).
		WithArgs(service.TokenQuotaAlertStatusPending, 10).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(101)))
	mock.ExpectExec("UPDATE token_quota_alerts").
		WithArgs(service.TokenQuotaAlertStatusClaimed, now, now.Add(ttl), service.TokenQuotaAlertStatusPending, int64(101)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	alert := tokenQuotaAlertFixture()
	alert.ID = 101
	alert.Status = service.TokenQuotaAlertStatusClaimed
	alert.ClaimedAt = &now
	expiresAt := now.Add(ttl)
	alert.ExpiresAt = &expiresAt
	mock.ExpectQuery("SELECT a.id, a.event_id").
		WithArgs(int64(101)).
		WillReturnRows(tokenQuotaAlertRows().AddRow(
			alert.ID, alert.EventID, alert.UserID, "user42@example.com", alert.RuleID, alert.RuleName,
			alert.ProjectionID, alert.MetricCode, alert.RuleMode, alert.PeriodType,
			alert.PeriodStart, alert.PeriodEnd, alert.QuotaLimit, alert.QuotaUsed,
			alert.QuotaRemaining, alert.RemainingPercent, alert.ThresholdPercent,
			[]byte(`{"user_id":42,"group_id":7}`), alert.Status, alert.ActiveKey,
			now, expiresAt, alert.CreatedAt, nil, nil,
		))
	mock.ExpectCommit()

	alerts, err := repository.ClaimPending(context.Background(), 10, ttl, now)
	require.NoError(t, err)
	require.Len(t, alerts, 1)
	require.Equal(t, int64(101), alerts[0].ID)
	require.Equal(t, service.TokenQuotaAlertStatusClaimed, alerts[0].Status)
	require.Equal(t, "user42@example.com", alerts[0].UserEmail)
	require.Equal(t, float64(15), alerts[0].RemainingPercent)
	require.Equal(t, float64(42), alerts[0].Dimensions["user_id"])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTokenQuotaAlertRepositoryClaimReturnsEmptyWithoutPendingRows(t *testing.T) {
	repository, mock, _ := newTokenQuotaAlertRepositoryTest(t)
	now := time.Now().UTC()

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE token_quota_alerts").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT id\nFROM token_quota_alerts").
		WithArgs(service.TokenQuotaAlertStatusPending, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectCommit()

	alerts, err := repository.ClaimPending(context.Background(), 5, time.Minute, now)
	require.NoError(t, err)
	require.Empty(t, alerts)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTokenQuotaAlertRepositoryResolvesOnlyActiveRules(t *testing.T) {
	repository, mock, _ := newTokenQuotaAlertRepositoryTest(t)
	periodStart := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	now := periodStart.Add(12 * time.Hour)

	mock.ExpectExec("UPDATE token_quota_alerts").
		WithArgs(
			service.TokenQuotaAlertStatusResolved, now, int64(42), "D", periodStart,
			service.TokenQuotaAlertStatusPending, service.TokenQuotaAlertStatusClaimed,
			int64(18), int64(19),
		).
		WillReturnResult(sqlmock.NewResult(0, 2))
	err := repository.ResolveActive(context.Background(), 42, []int64{18, 19}, tokenstat.PeriodDay, periodStart, now)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func tokenQuotaAlertRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "event_id", "user_id", "user_email", "rule_id", "rule_name", "projection_id",
		"metric_code", "rule_mode", "period_type", "period_start", "period_end",
		"quota_limit", "quota_used", "quota_remaining", "remaining_percent",
		"threshold_percent", "dimension_json", "alert_status", "active_key",
		"claimed_at", "expires_at", "created_at", "resolved_at", "expired_at",
	})
}
