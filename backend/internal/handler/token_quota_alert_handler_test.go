package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type tokenQuotaAlertClaimerStub struct {
	alerts    []service.TokenQuotaAlert
	limit     int
	ttl       time.Duration
	callCount int
}

func (s *tokenQuotaAlertClaimerStub) Claim(_ context.Context, limit int, ttl time.Duration) ([]service.TokenQuotaAlert, error) {
	s.limit = limit
	s.ttl = ttl
	s.callCount++
	if s.callCount > 1 {
		return []service.TokenQuotaAlert{}, nil
	}
	return s.alerts, nil
}

func tokenQuotaAlertHandlerRouter(claimer tokenQuotaAlertClaimer) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewTokenQuotaAlertHandlerWithClaimer(claimer, 100, 30*time.Minute)
	router.POST("/claim", handler.Claim)
	return router
}

func TestTokenQuotaAlertHandlerClaimsOnlyOnceAndReturnsContract(t *testing.T) {
	start := time.Date(2026, 11, 30, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	claimer := &tokenQuotaAlertClaimerStub{alerts: []service.TokenQuotaAlert{{
		ID: 1001, EventID: "event-1", UserID: 42, UserEmail: "user42@example.com",
		RuleID: 18, RuleName: "daily-user", ProjectionID: 7, MetricCode: "total_tokens",
		RuleMode: "ENFORCE", PeriodType: "D", PeriodStart: start, PeriodEnd: start.Add(24 * time.Hour),
		QuotaLimit: 1000, QuotaUsed: 850, QuotaRemaining: 150,
		RemainingPercent: 15, ThresholdPercent: 20,
		Dimensions: map[string]any{"user_id": float64(42), "group_id": float64(7)},
	}}}
	router := tokenQuotaAlertHandlerRouter(claimer)

	request := httptest.NewRequest(http.MethodPost, "/claim", bytes.NewBufferString(`{"limit":10,"claimed_ttl_seconds":120}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.JSONEq(t, `{
	  "code":0,
	  "message":"success",
	  "data":{"items":[
	    {
	      "alert_id":1001,
	      "event_id":"event-1",
	      "user_id":"user42@example.com",
	      "rule":{"id":18,"name":"daily-user","projection_id":7,"mode":"ENFORCE","metric_code":"total_tokens","period_type":"D","limit":1000,"threshold_percent":20},
	      "period":{"type":"D","start":"2026-11-30T00:00:00+08:00","end":"2026-12-01T00:00:00+08:00"},
	      "quota":{"limit":1000,"used":850,"remaining":150,"used_percent":85,"remaining_percent":15},
	      "dimensions":{"user_id":42,"group_id":7}
	    }
	  ]}
	}`, recorder.Body.String())
	require.Equal(t, 10, claimer.limit)
	require.Equal(t, 2*time.Minute, claimer.ttl)

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/claim", bytes.NewBufferString(`{}`)))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"items":[]`)
	require.Equal(t, 100, claimer.limit)
	require.Equal(t, 30*time.Minute, claimer.ttl)
}

func TestTokenQuotaAlertHandlerRejectsInvalidParameters(t *testing.T) {
	claimer := &tokenQuotaAlertClaimerStub{}
	router := tokenQuotaAlertHandlerRouter(claimer)
	for _, body := range []string{
		`{"limit":101}`,
		`{"limit":-1}`,
		`{"claimed_ttl_seconds":59}`,
		`{"claimed_ttl_seconds":3601}`,
		`{"unknown":true}`,
		`{"limit":1}{"limit":2}`,
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/claim", bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusBadRequest, recorder.Code, body)
	}
	require.Zero(t, claimer.callCount)
}
