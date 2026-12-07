package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLogIngestDefaults(t *testing.T) {
	resetViperWithJWTSecret(t)

	cfg, err := Load()
	require.NoError(t, err)
	require.False(t, cfg.LogIngest.Enabled)
	require.Equal(t, "/var/log/iba/aiwork", cfg.LogIngest.Dir)
	require.Equal(t, "info.log", cfg.LogIngest.ActiveFile)
	require.Equal(t, "info.log.1", cfg.LogIngest.BackupFile)
	require.Equal(t, int64(100*1024*1024), cfg.LogIngest.MaxFileBytes)
	require.Equal(t, int64(100*1024*1024), cfg.LogIngest.MaxUploadBytes)
	require.Equal(t, int64(100*1024*1024+64*1024), cfg.LogIngest.RequestBodyLimitBytes())
}

func TestValidateLogIngestConfig(t *testing.T) {
	validToken := strings.Repeat("a", 32)
	valid := LogIngestConfig{
		Enabled:           true,
		AccessToken:       validToken,
		Dir:               "/tmp/log-ingest",
		ActiveFile:        "info.log",
		BackupFile:        "info.log.1",
		MaxFileBytes:      100,
		MaxUploadBytes:    50,
		MinFreeBytes:      10,
		RequestsPerMinute: 10,
	}
	require.NoError(t, validateLogIngestConfig(valid))
	require.NoError(t, validateLogIngestConfig(LogIngestConfig{}))

	tests := []struct {
		name   string
		mutate func(*LogIngestConfig)
		error  string
	}{
		{name: "missing token", mutate: func(c *LogIngestConfig) { c.AccessToken = "" }, error: "access_token is required"},
		{name: "short token", mutate: func(c *LogIngestConfig) { c.AccessToken = "short" }, error: "at least 32 bytes"},
		{name: "missing dir", mutate: func(c *LogIngestConfig) { c.Dir = "" }, error: "dir is required"},
		{name: "active path", mutate: func(c *LogIngestConfig) { c.ActiveFile = "../info.log" }, error: "file name"},
		{name: "same names", mutate: func(c *LogIngestConfig) { c.BackupFile = c.ActiveFile }, error: "must differ"},
		{name: "upload above file", mutate: func(c *LogIngestConfig) { c.MaxUploadBytes = c.MaxFileBytes + 1 }, error: "no greater than max_file_bytes"},
		{name: "zero rate", mutate: func(c *LogIngestConfig) { c.RequestsPerMinute = 0 }, error: "requests_per_minute"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := valid
			test.mutate(&cfg)
			require.ErrorContains(t, validateLogIngestConfig(cfg), test.error)
		})
	}
}

func TestLogIngestTokenFallsBackToExternalProvisioningToken(t *testing.T) {
	cfg := &Config{
		ExternalAPIKeyProvisioning: ExternalAPIKeyProvisioningConfig{
			AccessToken: "external_0123456789abcdef0123456789abcdef",
		},
	}
	normalizeLogIngestCredentials(cfg)
	require.Equal(t, cfg.ExternalAPIKeyProvisioning.AccessToken, cfg.LogIngest.AccessToken)

	cfg.LogIngest.AccessToken = "dedicated_0123456789abcdef0123456789"
	normalizeLogIngestCredentials(cfg)
	require.Equal(t, "dedicated_0123456789abcdef0123456789", cfg.LogIngest.AccessToken)
}
