package migrations

import (
	"os"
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

func TestTokenQuotaAlertCompanyCompatibility(t *testing.T) {
	upgrade, err := FS.ReadFile("162_align_token_quota_alert_company.sql")
	require.NoError(t, err)
	upgradeSQL := string(upgrade)
	require.Contains(t, upgradeSQL, "alert_status")
	require.Contains(t, upgradeSQL, "dimension_json LONGTEXT")
	require.Contains(t, upgradeSQL, "event_id CHAR(64) CHARACTER SET utf8mb4")
	require.Contains(t, upgradeSQL, "active_key VARCHAR(128) CHARACTER SET utf8mb4")

	manual, err := os.ReadFile("../sqlArchiving/182_create_token_quota_alerts.sql")
	require.NoError(t, err)
	manualSQL := string(manual)
	require.Contains(t, manualSQL, "dimension_json LONGTEXT NULL")
	require.Contains(t, manualSQL, "alert_status VARCHAR(16) NOT NULL")
	require.Contains(t, manualSQL, "event_id CHAR(64) CHARACTER SET utf8mb4")
	require.Contains(t, manualSQL, "active_key VARCHAR(128) CHARACTER SET utf8mb4")
	require.Contains(t, manualSQL, "KEY idx_token_quota_alert_claim (alert_status, created_at)")
	require.NotContains(t, manualSQL, "dimension_json JSON")
	require.NotContains(t, manualSQL, "CHARACTER SET ascii")
	require.NotContains(t, manualSQL, "  status VARCHAR")
}

func TestTokenQuotaAlertNullDimensionsUpgrade(t *testing.T) {
	sql, err := FS.ReadFile("163_allow_null_token_quota_alert_dimensions.sql")
	require.NoError(t, err)
	require.Contains(t, string(sql), "MODIFY COLUMN dimension_json LONGTEXT NULL")
}
