-- Align the initial alert table with target database constraints:
-- LONGTEXT instead of JSON, non-keyword alert_status, and utf8mb4 identifiers.
-- The rename is conditional so this migration is also safe after manually
-- running the compatible 182 archive script.
SET @sub2api_has_token_quota_alert_status = (
  SELECT COUNT(*)
  FROM information_schema.columns
  WHERE table_schema = DATABASE()
    AND table_name = 'token_quota_alerts'
    AND column_name = 'status'
);
SET @sub2api_rename_token_quota_alert_status = IF(
  @sub2api_has_token_quota_alert_status > 0,
  'ALTER TABLE token_quota_alerts CHANGE COLUMN `status` alert_status VARCHAR(16) NOT NULL',
  'DO 0'
);
PREPARE sub2api_rename_token_quota_alert_status_stmt FROM @sub2api_rename_token_quota_alert_status;
EXECUTE sub2api_rename_token_quota_alert_status_stmt;
DEALLOCATE PREPARE sub2api_rename_token_quota_alert_status_stmt;

ALTER TABLE token_quota_alerts
  MODIFY COLUMN dimension_json LONGTEXT NOT NULL,
  MODIFY COLUMN event_id CHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NOT NULL,
  MODIFY COLUMN active_key VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NULL;
