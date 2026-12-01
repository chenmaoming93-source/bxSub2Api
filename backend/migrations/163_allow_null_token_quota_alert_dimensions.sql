-- Target database does not allow NOT NULL on LONGTEXT columns.
ALTER TABLE token_quota_alerts
  MODIFY COLUMN dimension_json LONGTEXT NULL;
