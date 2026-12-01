package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTokenQuotaAlertDefaults(t *testing.T) {
	resetViperWithJWTSecret(t)

	cfg, err := Load()
	require.NoError(t, err)
	require.False(t, cfg.TokenQuotaAlert.Enabled)
	require.Equal(t, 20.0, cfg.TokenQuotaAlert.RemainingPercentThreshold)
	require.Equal(t, 256, cfg.TokenQuotaAlert.QueueSize)
	require.Equal(t, 1, cfg.TokenQuotaAlert.WorkerCount)
	require.Equal(t, 1800, cfg.TokenQuotaAlert.DedupeTTLSeconds)
	require.Equal(t, 100, cfg.TokenQuotaAlert.MaxClaimLimit)
	require.Equal(t, 1800, cfg.TokenQuotaAlert.DefaultClaimedTTLSeconds)
	require.Equal(t, 90, cfg.TokenQuotaAlert.RetentionDays)
}

func TestValidateTokenQuotaAlertConfig(t *testing.T) {
	valid := TokenQuotaAlertConfig{
		Enabled:                   true,
		RemainingPercentThreshold: 20,
		QueueSize:                 256,
		WorkerCount:               1,
		DedupeTTLSeconds:          1800,
		ConsumerToken:             "consumer_0123456789abcdef0123456789abcdef",
		MaxClaimLimit:             100,
		DefaultClaimedTTLSeconds:  1800,
		RetentionDays:             90,
	}
	require.NoError(t, validateTokenQuotaAlertConfig(valid))
	require.NoError(t, validateTokenQuotaAlertConfig(TokenQuotaAlertConfig{}))

	tests := []struct {
		name   string
		mutate func(*TokenQuotaAlertConfig)
		err    string
	}{
		{name: "threshold zero", mutate: func(c *TokenQuotaAlertConfig) { c.RemainingPercentThreshold = 0 }, err: "remaining_percent_threshold"},
		{name: "threshold high", mutate: func(c *TokenQuotaAlertConfig) { c.RemainingPercentThreshold = 101 }, err: "remaining_percent_threshold"},
		{name: "missing token", mutate: func(c *TokenQuotaAlertConfig) { c.ConsumerToken = "" }, err: "consumer_token is required"},
		{name: "short token", mutate: func(c *TokenQuotaAlertConfig) { c.ConsumerToken = "short" }, err: "at least 32 bytes"},
		{name: "queue", mutate: func(c *TokenQuotaAlertConfig) { c.QueueSize = 0 }, err: "queue_size"},
		{name: "worker", mutate: func(c *TokenQuotaAlertConfig) { c.WorkerCount = 0 }, err: "worker_count"},
		{name: "ttl", mutate: func(c *TokenQuotaAlertConfig) { c.DedupeTTLSeconds = 0 }, err: "dedupe_ttl_seconds"},
		{name: "max claim", mutate: func(c *TokenQuotaAlertConfig) { c.MaxClaimLimit = 101 }, err: "max_claim_limit"},
		{name: "claimed ttl", mutate: func(c *TokenQuotaAlertConfig) { c.DefaultClaimedTTLSeconds = 59 }, err: "default_claimed_ttl_seconds"},
		{name: "retention", mutate: func(c *TokenQuotaAlertConfig) { c.RetentionDays = 0 }, err: "retention_days"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := valid
			test.mutate(&cfg)
			require.ErrorContains(t, validateTokenQuotaAlertConfig(cfg), test.err)
		})
	}
}

func TestTokenQuotaAlertConsumerTokenFallsBackToExternalProvisioningToken(t *testing.T) {
	cfg := &Config{
		ExternalAPIKeyProvisioning: ExternalAPIKeyProvisioningConfig{
			AccessToken: "external_0123456789abcdef0123456789abcdef",
		},
	}
	normalizeTokenQuotaAlertCredentials(cfg)
	require.Equal(t, "external_0123456789abcdef0123456789abcdef", cfg.TokenQuotaAlert.ConsumerToken)

	cfg.TokenQuotaAlert.ConsumerToken = "dedicated_0123456789abcdef0123456789"
	normalizeTokenQuotaAlertCredentials(cfg)
	require.Equal(t, "dedicated_0123456789abcdef0123456789", cfg.TokenQuotaAlert.ConsumerToken)
}
