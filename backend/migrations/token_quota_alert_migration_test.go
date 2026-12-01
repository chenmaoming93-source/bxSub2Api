package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTokenQuotaAlertMigrationIsIdempotentAndClaimable(t *testing.T) {
	content, err := FS.ReadFile("161_create_token_quota_alerts.sql")
	require.NoError(t, err)
	sql := string(content)
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS token_quota_alerts")
	require.Contains(t, sql, "UNIQUE KEY uk_token_quota_alert_event (event_id)")
	require.Contains(t, sql, "UNIQUE KEY uk_token_quota_alert_active (active_key)")
	require.Contains(t, sql, "KEY idx_token_quota_alert_claim (status, created_at)")
	require.Contains(t, sql, "KEY idx_token_quota_alert_user_period (user_id, period_type, period_start)")
	require.Contains(t, sql, "active_key VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NULL")
	require.NotContains(t, strings.ToUpper(sql), "DROP TABLE")
}
