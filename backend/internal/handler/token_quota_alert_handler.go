package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type tokenQuotaAlertClaimer interface {
	Claim(context.Context, int, time.Duration) ([]service.TokenQuotaAlert, error)
}

type TokenQuotaAlertHandler struct {
	claimer    tokenQuotaAlertClaimer
	maxClaim   int
	defaultTTL time.Duration
}

func NewTokenQuotaAlertHandler(runtime *service.QuotaAlertRuntime, cfg *config.Config) *TokenQuotaAlertHandler {
	var claimer tokenQuotaAlertClaimer
	if runtime != nil {
		claimer = runtime.Service
	}
	maxClaim := 100
	defaultTTL := 30 * time.Minute
	if cfg != nil {
		if cfg.TokenQuotaAlert.MaxClaimLimit > 0 {
			maxClaim = cfg.TokenQuotaAlert.MaxClaimLimit
		}
		if cfg.TokenQuotaAlert.DefaultClaimedTTLSeconds > 0 {
			defaultTTL = time.Duration(cfg.TokenQuotaAlert.DefaultClaimedTTLSeconds) * time.Second
		}
	}
	return &TokenQuotaAlertHandler{claimer: claimer, maxClaim: maxClaim, defaultTTL: defaultTTL}
}

func NewTokenQuotaAlertHandlerWithClaimer(claimer tokenQuotaAlertClaimer, maxClaim int, defaultTTL time.Duration) *TokenQuotaAlertHandler {
	return &TokenQuotaAlertHandler{claimer: claimer, maxClaim: maxClaim, defaultTTL: defaultTTL}
}

type tokenQuotaAlertClaimRequest struct {
	Limit             int `json:"limit"`
	ClaimedTTLSeconds int `json:"claimed_ttl_seconds"`
}

type tokenQuotaAlertRuleResponse struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	ProjectionID     int64   `json:"projection_id"`
	Mode             string  `json:"mode"`
	MetricCode       string  `json:"metric_code"`
	PeriodType       string  `json:"period_type"`
	Limit            int64   `json:"limit"`
	ThresholdPercent float64 `json:"threshold_percent"`
}

type tokenQuotaAlertPeriodResponse struct {
	Type  string    `json:"type"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type tokenQuotaAlertQuotaResponse struct {
	Limit            int64   `json:"limit"`
	Used             int64   `json:"used"`
	Remaining        int64   `json:"remaining"`
	UsedPercent      float64 `json:"used_percent"`
	RemainingPercent float64 `json:"remaining_percent"`
}

type tokenQuotaAlertResponse struct {
	AlertID    int64                         `json:"alert_id"`
	EventID    string                        `json:"event_id"`
	UserID     string                        `json:"user_id"`
	Rule       tokenQuotaAlertRuleResponse   `json:"rule"`
	Period     tokenQuotaAlertPeriodResponse `json:"period"`
	Quota      tokenQuotaAlertQuotaResponse  `json:"quota"`
	Dimensions map[string]any                `json:"dimensions"`
}

type tokenQuotaAlertClaimResponse struct {
	Items []tokenQuotaAlertResponse `json:"items"`
}

// Claim returns pending alerts exactly once. There is intentionally no ACK/NACK.
func (h *TokenQuotaAlertHandler) Claim(c *gin.Context) {
	var request tokenQuotaAlertClaimRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil && !errors.Is(err, io.EOF) {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	if h == nil || h.claimer == nil {
		response.Error(c, http.StatusServiceUnavailable, "TOKEN_QUOTA_ALERTS_UNAVAILABLE")
		return
	}
	limit := request.Limit
	if limit == 0 {
		limit = h.maxClaim
	}
	if limit < 0 || limit > h.maxClaim {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	ttl := h.defaultTTL
	if request.ClaimedTTLSeconds != 0 {
		ttl = time.Duration(request.ClaimedTTLSeconds) * time.Second
	}
	if ttl < 60*time.Second || ttl > 3600*time.Second {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	alerts, err := h.claimer.Claim(c.Request.Context(), limit, ttl)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "TOKEN_QUOTA_ALERTS_UNAVAILABLE")
		return
	}
	items := make([]tokenQuotaAlertResponse, 0, len(alerts))
	for _, alert := range alerts {
		usedPercent := 0.0
		if alert.QuotaLimit > 0 {
			usedPercent = float64(alert.QuotaUsed) / float64(alert.QuotaLimit) * 100
			if usedPercent > 100 {
				usedPercent = 100
			}
		}
		userID := strings.TrimSpace(alert.UserEmail)
		if userID == "" {
			userID = strconv.FormatInt(alert.UserID, 10)
		}
		items = append(items, tokenQuotaAlertResponse{
			AlertID: alert.ID,
			EventID: alert.EventID,
			UserID:  userID,
			Rule: tokenQuotaAlertRuleResponse{
				ID: alert.RuleID, Name: alert.RuleName, ProjectionID: alert.ProjectionID,
				Mode: alert.RuleMode, MetricCode: alert.MetricCode, PeriodType: alert.PeriodType,
				Limit: alert.QuotaLimit, ThresholdPercent: alert.ThresholdPercent,
			},
			Period: tokenQuotaAlertPeriodResponse{
				Type: alert.PeriodType, Start: alert.PeriodStart, End: alert.PeriodEnd,
			},
			Quota: tokenQuotaAlertQuotaResponse{
				Limit: alert.QuotaLimit, Used: alert.QuotaUsed, Remaining: alert.QuotaRemaining,
				UsedPercent: usedPercent, RemainingPercent: alert.RemainingPercent,
			},
			Dimensions: alert.Dimensions,
		})
	}
	response.Success(c, tokenQuotaAlertClaimResponse{Items: items})
}
