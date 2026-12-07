package routes

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	tokenstat "github.com/Wei-Shaw/sub2api/internal/service/tokenstat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type integrationProvisioningServiceStub struct{}

type integrationTokenUsageServiceStub struct{}

type integrationQuotaResetterStub struct{}

type integrationQuotaAlertClaimerStub struct{}

func (integrationQuotaAlertClaimerStub) Claim(context.Context, int, time.Duration) ([]service.TokenQuotaAlert, error) {
	start := time.Date(2026, 11, 30, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	return []service.TokenQuotaAlert{{
		ID: 1, EventID: "event-1", UserID: 42, RuleID: 18, RuleName: "daily",
		ProjectionID: 7, MetricCode: "total_tokens", RuleMode: "ENFORCE",
		PeriodType: "D", PeriodStart: start, PeriodEnd: start.Add(24 * time.Hour),
		QuotaLimit: 1000, QuotaUsed: 850, QuotaRemaining: 150,
		RemainingPercent: 15, ThresholdPercent: 20,
		Dimensions: map[string]any{"user_id": float64(42)},
	}}, nil
}

func (integrationQuotaResetterStub) ResetQuotaUsage(context.Context, tokenstat.ResetIdentityDiscoveryRequest) (tokenstat.QuotaResetResult, error) {
	return tokenstat.QuotaResetResult{Status: tokenstat.QuotaResetStatusReset, MatchedQuotaCount: 1, MatchedUsageCount: 1, ResetCount: 1}, nil
}

func (integrationTokenUsageServiceStub) ResolveQuotaResetDimensions(context.Context, service.ExternalTokenQuotaResetDimensions) (map[tokenstat.DimensionCode]tokenstat.DimensionValue, error) {
	return map[tokenstat.DimensionCode]tokenstat.DimensionValue{tokenstat.DimensionUserID: tokenstat.Int64Value(42)}, nil
}

func (integrationTokenUsageServiceStub) QueryCurrentUsage(_ context.Context, _ service.ExternalTokenUsageInput) (service.ExternalTokenUsageResult, error) {
	zero := int64(0)
	return service.ExternalTokenUsageResult{Dimensions: service.ExternalTokenUsageDimensions{UserID: 1, GroupID: 2, APIKeyID: 3, RouteAlias: "gpt-main"}, Metric: "total_tokens", Timezone: "Asia/Shanghai", Day: service.ExternalTokenUsagePeriodResult{DimensionConfigured: true, TotalTokens: &zero}}, nil
}

func (integrationTokenUsageServiceStub) QueryDailyUsage(_ context.Context, _ service.ExternalDailyUsageInput) (service.ExternalDailyUsageResult, error) {
	return service.ExternalDailyUsageResult{
		GroupID: 2, APIKeyID: 3, ProjectionID: 7, Metric: "total_tokens", Timezone: "Asia/Shanghai",
		DimensionConfigured: true, Complete: true,
		Days: []service.ExternalDailyUsageDay{{Date: "2026-07-01", TotalTokens: 12500}},
	}, nil
}

func (integrationTokenUsageServiceStub) QuerySceneAccountDailyUsage(_ context.Context, _ service.SceneAccountDailyUsageInput) (*service.SceneAccountDailyUsageResult, error) {
	return &service.SceneAccountDailyUsageResult{Timezone: "Asia/Shanghai", Complete: true, ProjectionID: 7, Days: []service.SceneAccountDailyUsageDay{}}, nil
}

func (integrationTokenUsageServiceStub) QueryDailyUsageFilled(_ context.Context, _ service.ExternalDailyUsageInput) (service.ExternalDailyUsageResult, error) {
	return service.ExternalDailyUsageResult{
		GroupID: 2, APIKeyID: 3, ProjectionID: 7, Metric: "total_tokens", Timezone: "Asia/Shanghai",
		DimensionConfigured: true, Complete: true,
		Days: []service.ExternalDailyUsageDay{{Date: "2026-07-01", TotalTokens: 12500}, {Date: "2026-07-02", TotalTokens: 0}},
	}, nil
}

func (integrationTokenUsageServiceStub) QueryGroupUserUsage(_ context.Context, _ service.ExternalGroupUserUsageInput) (service.ExternalGroupUserUsageResult, error) {
	return service.ExternalGroupUserUsageResult{
		GroupID: 2, GroupName: "public", Timezone: "Asia/Shanghai",
		Users: []service.ExternalGroupUserUsageUser{}, Total: 0, Page: 1, PageSize: 100,
	}, nil
}

func (integrationProvisioningServiceStub) EnsurePlatformKey(_ context.Context, input service.EnsurePlatformKeyInput) (*service.EnsurePlatformKeyResult, error) {
	groupID := int64(2)
	return &service.EnsurePlatformKeyResult{
		User:   &service.User{ID: 1, Email: input.User, Username: "test"},
		APIKey: &service.APIKey{Key: "sk-test", GroupID: &groupID},
		Group:  &service.Group{ID: groupID, Name: input.GroupName},
	}, nil
}

func (integrationProvisioningServiceStub) ListGroupModelRoutes(_ context.Context, _ service.ListGroupModelRoutesInput) ([]service.GroupModelRouteProjection, error) {
	return []service.GroupModelRouteProjection{}, nil
}

func (integrationProvisioningServiceStub) ListGroupModelRoutesWithAttributes(_ context.Context, _ service.ListGroupModelRoutesInput) ([]service.GroupModelRoutesWithAttributesProjection, error) {
	return []service.GroupModelRoutesWithAttributesProjection{}, nil
}

func integrationRouter(cfg config.ExternalAPIKeyProvisioningConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	v1 := router.Group("/api/v1")
	RegisterIntegrationRoutes(
		v1,
		handler.NewExternalProvisioningHandler(integrationProvisioningServiceStub{}),
		handler.NewExternalTokenUsageHandlerWithServices(integrationTokenUsageServiceStub{}, integrationQuotaResetterStub{}, integrationTokenUsageServiceStub{}),
		handler.NewExternalSceneAccountDailyUsageHandlerWithQuerier(integrationTokenUsageServiceStub{}),
		nil,
		nil,
		middleware.ExternalProvisioningAuth(cfg),
		middleware.NewProvisioningHardening(nil, nil).Middleware(),
		nil,
		nil,
		nil,
		nil,
	)
	return router
}

func TestIntegrationRoutes_TokenUsageExternalTokenOnlyAndUnique(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	router := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token})
	path := "/api/v1/integrations/token-usage/query"
	body := `{"username":"u@example.com","group_name":"public","api_key":"sk-key-value-1234567890","route_alias":"gpt-main"}`

	routes := router.Routes()
	count := 0
	for _, route := range routes {
		if route.Method == http.MethodPost && route.Path == path {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("token usage route count=%d, want 1", count)
	}

	for _, unauthorized := range []struct {
		token  string
		cookie string
	}{{}, {token: "Bearer fake-jwt"}, {cookie: "session=admin"}} {
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		if unauthorized.token != "" {
			request.Header.Set("Authorization", unauthorized.token)
		}
		if unauthorized.cookie != "" {
			request.Header.Set("Cookie", unauthorized.cookie)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("unauthorized status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	}

	response := performIntegrationRequest(router, path, "Bearer "+token, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"periods"`) {
		t.Fatalf("authorized status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestIntegrationRoutes_GroupUserUsageAuthAndUnique(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	router := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token})
	path := "/api/v1/integrations/token-usage/query/group-users"
	body := `{"group_name":"public"}`

	count := 0
	for _, route := range router.Routes() {
		if route.Method == http.MethodPost && route.Path == path {
			count++
		}
	}
	require.Equal(t, 1, count)
	require.Equal(t, http.StatusUnauthorized, performIntegrationRequest(router, path, "", body).Code)
	require.Equal(t, http.StatusUnauthorized, performIntegrationRequest(router, path, "Bearer wrong-token", body).Code)

	authorized := performIntegrationRequest(router, path, "Bearer "+token, body)
	require.Equal(t, http.StatusOK, authorized.Code, authorized.Body.String())
	require.Contains(t, authorized.Body.String(), `"group_name":"public"`)
	require.Contains(t, authorized.Body.String(), `"users":[]`)
}

func TestIntegrationRoutes_TokenQuotaResetAuthEnabledDisabledAndUnique(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	path := "/api/v1/integrations/token-usage/reset"
	body := `{"dimension_values":{"username":"u@example.com"},"metric_code":"total_tokens","period_type":"D"}`
	router := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token})
	count := 0
	for _, route := range router.Routes() {
		if route.Method == http.MethodPost && route.Path == path {
			count++
		}
	}
	require.Equal(t, 1, count)
	for _, credential := range []string{"", "Bearer wrong-token"} {
		require.Equal(t, http.StatusUnauthorized, performIntegrationRequest(router, path, credential, body).Code)
	}
	authorized := performIntegrationRequest(router, path, "Bearer "+token, body)
	require.Equal(t, http.StatusOK, authorized.Code, authorized.Body.String())
	require.Contains(t, authorized.Body.String(), `"status":"RESET"`)

	disabled := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: false, AccessToken: token})
	require.Equal(t, http.StatusNotFound, performIntegrationRequest(disabled, path, "Bearer "+token, body).Code)
}

func TestIntegrationRoutesTokenUsageDoesNotRequireProvisioningHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	v1 := router.Group("/api/v1")
	RegisterIntegrationRoutes(v1, nil, handler.NewExternalTokenUsageHandlerWithServices(integrationTokenUsageServiceStub{}, integrationQuotaResetterStub{}, integrationTokenUsageServiceStub{}), nil, nil, nil, func(c *gin.Context) { c.Next() }, func(c *gin.Context) { c.Next() }, nil, nil, nil, nil)
	routes := router.Routes()
	found := false
	for _, route := range routes {
		if route.Path == "/api/v1/integrations/token-usage/reset" {
			found = true
		}
	}
	require.True(t, found)
}

func TestIntegrationRoutesLogIngestUsesSeparateTokenAndAppendsFile(t *testing.T) {
	const token = "log_ingest_0123456789abcdef0123456789abcdef"
	logCfg := config.LogIngestConfig{
		Enabled:        true,
		AccessToken:    token,
		Dir:            t.TempDir(),
		ActiveFile:     "info.log",
		BackupFile:     "info.log.1",
		MaxFileBytes:   1024,
		MaxUploadBytes: 1024,
	}
	fullCfg := &config.Config{LogIngest: logCfg}
	logHandler := handler.NewLogIngestHandler(service.NewLogIngestService(fullCfg), fullCfg)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	v1 := router.Group("/api/v1")
	RegisterIntegrationRoutes(
		v1,
		nil,
		nil,
		nil,
		logHandler,
		nil,
		func(c *gin.Context) { c.Next() },
		func(c *gin.Context) { c.Next() },
		middleware.LogIngestAuth(logCfg),
		middleware.LogIngestRateLimit(middleware.NewLogIngestRateLimiter(1)),
		middleware.RequestBodyLimit(logCfg.RequestBodyLimitBytes()),
		nil,
	)

	path := "/api/v1/integrations/log-files/ingest"
	count := 0
	for _, route := range router.Routes() {
		if route.Method == http.MethodPost && route.Path == path {
			count++
		}
	}
	require.Equal(t, 1, count)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "error.log")
	require.NoError(t, err)
	_, err = part.Write([]byte("raw\ncontent"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusUnauthorized, recorder.Code)
	require.JSONEq(t, `{"code":401,"message":"INVALID_ACCESS_TOKEN"}`, recorder.Body.String())

	request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	got, err := os.ReadFile(filepath.Join(logCfg.Dir, logCfg.ActiveFile))
	require.NoError(t, err)
	require.Equal(t, []byte("raw\ncontent"), got)

	request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusTooManyRequests, recorder.Code)
	require.NotEmpty(t, recorder.Header().Get("Retry-After"))
}

func TestIntegrationRoutesTokenQuotaAlertClaimUsesSeparateConsumerToken(t *testing.T) {
	const consumerToken = "consumer_0123456789abcdef0123456789abcdef"
	alertCfg := config.TokenQuotaAlertConfig{
		Enabled: true, ConsumerToken: consumerToken, MaxClaimLimit: 100,
		DefaultClaimedTTLSeconds: 1800,
	}
	quotaHandler := handler.NewTokenQuotaAlertHandlerWithClaimer(
		integrationQuotaAlertClaimerStub{}, alertCfg.MaxClaimLimit,
		time.Duration(alertCfg.DefaultClaimedTTLSeconds)*time.Second,
	)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	v1 := router.Group("/api/v1")
	RegisterIntegrationRoutes(
		v1, nil, nil, nil, nil, quotaHandler,
		func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) },
		func(c *gin.Context) { c.Next() },
		nil, nil, nil,
		middleware.TokenQuotaAlertAuth(alertCfg),
	)

	path := "/api/v1/integrations/token-quota-alerts/claim"
	for _, route := range router.Routes() {
		if strings.Contains(route.Path, "/token-quota-alerts/") && route.Path != path {
			t.Fatalf("unexpected ACK/NACK-style route registered: %s %s", route.Method, route.Path)
		}
	}
	require.Equal(t, http.StatusUnauthorized, performIntegrationRequest(router, path, "", `{}`).Code)
	require.Equal(t, http.StatusUnauthorized, performIntegrationRequest(router, path, "Bearer wrong", `{}`).Code)
	authorized := performIntegrationRequest(router, path, "Bearer "+consumerToken, `{"limit":10}`)
	require.Equal(t, http.StatusOK, authorized.Code, authorized.Body.String())
	require.Contains(t, authorized.Body.String(), `"alert_id":1`)
	require.Contains(t, authorized.Body.String(), `"remaining_percent":15`)

	disabled := config.TokenQuotaAlertConfig{Enabled: false, ConsumerToken: consumerToken}
	router = gin.New()
	v1 = router.Group("/api/v1")
	RegisterIntegrationRoutes(
		v1, nil, nil, nil, nil, quotaHandler,
		func(c *gin.Context) { c.Next() }, func(c *gin.Context) { c.Next() },
		nil, nil, nil, middleware.TokenQuotaAlertAuth(disabled),
	)
	require.Equal(t, http.StatusNotFound, performIntegrationRequest(router, path, "Bearer "+consumerToken, `{}`).Code)
}

func performIntegrationRequest(router http.Handler, path, token, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", token)
	}
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestIntegrationRoutes_TokenUsageDailyExternalTokenOnlyAndUnique(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	router := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token})
	path := "/api/v1/integrations/token-usage/query/group-api-key/daily"
	body := `{"group_name":"public","api_key":"sk-key-value-1234567890","start_date":"2026-07-01","end_date":"2026-07-31"}`

	routes := router.Routes()
	count := 0
	for _, route := range routes {
		if route.Method == http.MethodPost && route.Path == path {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("token usage daily route count=%d, want 1", count)
	}

	for _, unauthorized := range []struct {
		token  string
		cookie string
	}{{}, {token: "Bearer fake-jwt"}, {cookie: "session=admin"}} {
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		if unauthorized.token != "" {
			request.Header.Set("Authorization", unauthorized.token)
		}
		if unauthorized.cookie != "" {
			request.Header.Set("Cookie", unauthorized.cookie)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("unauthorized status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	}

	hidden := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: false, AccessToken: token}), path, "Bearer "+token, body)
	if hidden.Code != http.StatusNotFound || !strings.Contains(hidden.Body.String(), "NOT_FOUND") {
		t.Fatalf("disabled: status=%d body=%s", hidden.Code, hidden.Body.String())
	}

	response := performIntegrationRequest(router, path, "Bearer "+token, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"days"`) {
		t.Fatalf("authorized status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestIntegrationRoutes_TokenUsageDailyCSVExternalTokenOnlyAndUnique(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	router := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token})
	path := "/api/v1/integrations/token-usage/query/group-api-key/daily/csv"
	body := `{"group_name":"public","api_key":"sk-key-value-1234567890","start_date":"2026-07-01","end_date":"2026-07-31"}`

	routes := router.Routes()
	count := 0
	for _, route := range routes {
		if route.Method == http.MethodPost && route.Path == path {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("token usage daily csv route count=%d, want 1", count)
	}

	for _, unauthorized := range []struct {
		token  string
		cookie string
	}{{}, {token: "Bearer fake-jwt"}, {cookie: "session=admin"}} {
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		if unauthorized.token != "" {
			request.Header.Set("Authorization", unauthorized.token)
		}
		if unauthorized.cookie != "" {
			request.Header.Set("Cookie", unauthorized.cookie)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("unauthorized status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	}

	hidden := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: false, AccessToken: token}), path, "Bearer "+token, body)
	if hidden.Code != http.StatusNotFound || !strings.Contains(hidden.Body.String(), "NOT_FOUND") {
		t.Fatalf("disabled: status=%d body=%s", hidden.Code, hidden.Body.String())
	}

	response := performIntegrationRequest(router, path, "Bearer "+token, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "text/csv") || !strings.Contains(response.Body.String(), "date,total_tokens") {
		t.Fatalf("authorized status=%d contentType=%q body=%s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
}

func TestIntegrationRoutes_GroupModelRoutesAuthContract(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	path := "/api/v1/integrations/model-routes/list"
	body := `{"group_name":"public"}`

	for _, auth := range []string{"", "Token " + token, "Bearer wrong"} {
		response := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token}), path, auth, body)
		if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "INVALID_ACCESS_TOKEN") {
			t.Fatalf("auth %q: status=%d body=%s", auth, response.Code, response.Body.String())
		}
	}

	hidden := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: false, AccessToken: token}), path, "Bearer "+token, body)
	if hidden.Code != http.StatusNotFound || !strings.Contains(hidden.Body.String(), "NOT_FOUND") {
		t.Fatalf("disabled: status=%d body=%s", hidden.Code, hidden.Body.String())
	}

	success := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token}), path, "Bearer "+token, body)
	if success.Code != http.StatusOK || !strings.Contains(success.Body.String(), `"routes":[]`) {
		t.Fatalf("success: status=%d body=%s", success.Code, success.Body.String())
	}
}

func TestIntegrationRoutes_GetOrCreateAuthRegression(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	router := integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token})
	body := `{"user":"u@example.com","platform":"openai","group_name":"public"}`

	unauthorized := performIntegrationRequest(router, "/api/v1/integrations/api-keys/getOrCreate", "", body)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d body=%s", unauthorized.Code, unauthorized.Body.String())
	}
	authorized := performIntegrationRequest(router, "/api/v1/integrations/api-keys/getOrCreate", "Bearer "+token, body)
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorized status=%d body=%s", authorized.Code, authorized.Body.String())
	}
}

func TestIntegrationRoutes_SceneAccountDailyAuthContract(t *testing.T) {
	const token = "secret_0123456789abcdef0123456789abcdef"
	path := "/api/v1/integrations/token-usage/query/scene-account/daily"
	body := `{"start_date":"2026-08-01","end_date":"2026-08-02"}`

	unauthorized := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token}), path, "", body)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d body=%s", unauthorized.Code, unauthorized.Body.String())
	}
	response := performIntegrationRequest(integrationRouter(config.ExternalAPIKeyProvisioningConfig{Enabled: true, AccessToken: token}), path, "Bearer "+token, body)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"projection_id":7`) {
		t.Fatalf("authorized status=%d body=%s", response.Code, response.Body.String())
	}
}
