package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service/tokenstat"
)

const (
	TokenQuotaAlertStatusPending  = "PENDING"
	TokenQuotaAlertStatusClaimed  = "CLAIMED"
	TokenQuotaAlertStatusResolved = "RESOLVED"
	TokenQuotaAlertStatusExpired  = "EXPIRED"
)

var defaultQuotaAlertService atomic.Pointer[QuotaAlertService]

// TokenQuotaAlert is one durable low-quota notification task.
type TokenQuotaAlert struct {
	ID               int64
	EventID          string
	UserID           int64
	UserEmail        string
	RuleID           int64
	RuleName         string
	ProjectionID     int64
	MetricCode       string
	RuleMode         string
	PeriodType       string
	PeriodStart      time.Time
	PeriodEnd        time.Time
	QuotaLimit       int64
	QuotaUsed        int64
	QuotaRemaining   int64
	RemainingPercent float64
	ThresholdPercent float64
	Dimensions       map[string]any
	Status           string
	ActiveKey        string
	ClaimedAt        *time.Time
	ExpiresAt        *time.Time
	CreatedAt        time.Time
	ResolvedAt       *time.Time
	ExpiredAt        *time.Time
}

// QuotaAlertStore persists, claims and resolves low-quota alerts.
type QuotaAlertStore interface {
	InsertIfNoActive(ctx context.Context, alert TokenQuotaAlert) (bool, error)
	ClaimPending(ctx context.Context, limit int, claimedTTL time.Duration, now time.Time) ([]TokenQuotaAlert, error)
	ResolveActive(ctx context.Context, userID int64, ruleIDs []int64, periodType tokenstat.PeriodType, periodStart time.Time, now time.Time) error
}

// QuotaAlertService evaluates successfully written Tokenstat events and appends
// low-quota records. It never calls an external notification endpoint.
type QuotaAlertService struct {
	cfg      config.TokenQuotaAlertConfig
	store    QuotaAlertStore
	location *time.Location

	checkQuota func(context.Context, time.Time, map[tokenstat.DimensionCode]tokenstat.DimensionValue) []tokenstat.QuotaDecision

	queue    chan tokenstat.UsageEvent
	stop     chan struct{}
	stopOnce sync.Once
	workers  sync.WaitGroup
}

func NewQuotaAlertService(cfg *config.Config, store QuotaAlertStore) *QuotaAlertService {
	if cfg == nil {
		return &QuotaAlertService{}
	}
	location, err := time.LoadLocation(cfg.Gateway.DynamicTokenStatistics.Timezone)
	if err != nil {
		location = time.UTC
	}
	alertCfg := cfg.TokenQuotaAlert
	return &QuotaAlertService{
		cfg:        alertCfg,
		store:      store,
		location:   location,
		checkQuota: tokenstat.CheckDefaultQuota,
		queue:      make(chan tokenstat.UsageEvent, alertCfg.QueueSize),
		stop:       make(chan struct{}),
	}
}

func (s *QuotaAlertService) Start() {
	if s == nil || !s.cfg.Enabled || s.store == nil || s.queue == nil {
		return
	}
	for i := 0; i < s.cfg.WorkerCount; i++ {
		s.workers.Add(1)
		go s.run()
	}
}

func (s *QuotaAlertService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		if s.stop != nil {
			close(s.stop)
		}
	})
	s.workers.Wait()
}

// TryObserve is the AsyncPipeline callback and never waits for evaluation or database work.
func (s *QuotaAlertService) TryObserve(event tokenstat.UsageEvent) {
	if s == nil || !s.cfg.Enabled || s.queue == nil {
		return
	}
	select {
	case s.queue <- event:
	default:
		slog.Warn("quota alert evaluation queue full", "user_id", event.Dimensions[tokenstat.DimensionUserID].Int64)
	}
}

// TryObserveDecisions handles quota checks made before a request is accepted.
// Those requests do not produce a usage event when enforcement rejects them.
func (s *QuotaAlertService) TryObserveDecisions(
	at time.Time,
	dimensions map[tokenstat.DimensionCode]tokenstat.DimensionValue,
	decisions []tokenstat.QuotaDecision,
) {
	if s == nil || !s.cfg.Enabled || len(dimensions) == 0 {
		return
	}
	userDimension, ok := dimensions[tokenstat.DimensionUserID]
	if !ok || userDimension.Type != tokenstat.ValueTypeInt64 {
		return
	}
	for _, decision := range decisions {
		if s.decisionReachesAlertThreshold(decision) {
			s.TryObserve(tokenstat.UsageEvent{OccurredAt: at, Dimensions: dimensions})
			return
		}
	}
}

func (s *QuotaAlertService) decisionReachesAlertThreshold(decision tokenstat.QuotaDecision) bool {
	rule := decision.Rule
	if rule.MetricCode != tokenstat.MetricTotalTokens || decision.Limit <= 0 {
		return false
	}
	if rule.Mode == tokenstat.QuotaModeObserve && !s.cfg.IncludeObserveRules {
		return false
	}
	userDimension, ok := rule.DimensionValues[tokenstat.DimensionUserID]
	if !ok || (userDimension.Type != tokenstat.ValueTypeWildcard && userDimension.Type != tokenstat.ValueTypeInt64) {
		return false
	}
	remaining := decision.Limit - decision.Used
	if remaining < 0 {
		remaining = 0
	}
	return float64(remaining)/float64(decision.Limit)*100 <= s.cfg.RemainingPercentThreshold
}

func (s *QuotaAlertService) run() {
	defer s.workers.Done()
	for {
		select {
		case event := <-s.queue:
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						slog.Error("quota alert evaluation panicked", "panic", recovered)
					}
				}()
				s.evaluate(event)
			}()
		case <-s.stop:
			return
		}
	}
}

func (s *QuotaAlertService) evaluate(event tokenstat.UsageEvent) {
	if len(event.Dimensions) == 0 || s.checkQuota == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	decisions := s.checkQuota(ctx, event.OccurredAt, event.Dimensions)
	for _, decision := range decisions {
		s.evaluateDecision(ctx, event, decision)
	}
}

func (s *QuotaAlertService) evaluateDecision(ctx context.Context, event tokenstat.UsageEvent, decision tokenstat.QuotaDecision) {
	rule := decision.Rule
	if rule.MetricCode != tokenstat.MetricTotalTokens || decision.Limit <= 0 {
		return
	}
	if rule.Mode == tokenstat.QuotaModeObserve && !s.cfg.IncludeObserveRules {
		return
	}
	userID, ok := quotaAlertUserID(rule, event.Dimensions)
	if !ok {
		return
	}
	remaining := decision.Limit - decision.Used
	if remaining < 0 {
		remaining = 0
	}
	remainingPercent := float64(remaining) / float64(decision.Limit) * 100
	if remainingPercent > s.cfg.RemainingPercentThreshold {
		return
	}

	dimensions := make(map[string]any, len(rule.DimensionCodes))
	for _, code := range rule.DimensionCodes {
		value, exists := event.Dimensions[code]
		if !exists || value.Type == tokenstat.ValueTypeWildcard {
			return
		}
		dimensions[string(code)] = dimensionJSONValue(value)
	}
	if _, exists := dimensions["user_id"]; !exists {
		return
	}

	now := time.Now().UTC()
	activeKey := quotaAlertActiveKey(rule.ID, decision.Period, userID)
	alert := TokenQuotaAlert{
		EventID:          quotaAlertEventID(activeKey, now),
		UserID:           userID,
		RuleID:           rule.ID,
		RuleName:         rule.Name,
		ProjectionID:     rule.ProjectionID,
		MetricCode:       string(rule.MetricCode),
		RuleMode:         string(rule.Mode),
		PeriodType:       string(decision.Period.Type),
		PeriodStart:      decision.Period.Start,
		PeriodEnd:        decision.Period.End,
		QuotaLimit:       decision.Limit,
		QuotaUsed:        decision.Used,
		QuotaRemaining:   remaining,
		RemainingPercent: remainingPercent,
		ThresholdPercent: s.cfg.RemainingPercentThreshold,
		Dimensions:       dimensions,
		Status:           TokenQuotaAlertStatusPending,
		ActiveKey:        activeKey,
		CreatedAt:        now,
	}
	if s.store == nil {
		return
	}
	if _, err := s.store.InsertIfNoActive(ctx, alert); err != nil {
		slog.Warn("failed to persist quota alert", "rule_id", rule.ID, "user_id", alert.UserID, "error", err)
	}
}

func (s *QuotaAlertService) ClearQuotaAlerts(
	ctx context.Context,
	userID int64,
	ruleIDs []int64,
	periodType tokenstat.PeriodType,
	periodStart time.Time,
) error {
	if s == nil || s.store == nil || userID <= 0 || len(ruleIDs) == 0 {
		return nil
	}
	return s.store.ResolveActive(ctx, userID, ruleIDs, periodType, periodStart, time.Now().UTC())
}

// ClaimPending atomically moves pending alerts into their non-retryable claimed state.
func (s *QuotaAlertService) Claim(ctx context.Context, limit int, claimedTTL time.Duration) ([]TokenQuotaAlert, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("quota alert store unavailable")
	}
	if limit <= 0 || limit > s.cfg.MaxClaimLimit {
		return nil, fmt.Errorf("claim limit must be between 1 and %d", s.cfg.MaxClaimLimit)
	}
	if claimedTTL < 60*time.Second || claimedTTL > 3600*time.Second {
		return nil, fmt.Errorf("claimed ttl must be between 60 and 3600 seconds")
	}
	return s.store.ClaimPending(ctx, limit, claimedTTL, time.Now().UTC())
}

func quotaAlertActiveKey(ruleID int64, period tokenstat.Period, userID int64) string {
	return fmt.Sprintf("%d:%s:%d:%d", ruleID, period.Type, period.Start.Unix(), userID)
}

func quotaAlertEventID(activeKey string, now time.Time) string {
	sum := sha256.Sum256([]byte(activeKey + "|" + strconv.FormatInt(now.UnixNano(), 10)))
	return hex.EncodeToString(sum[:])
}

func dimensionJSONValue(value tokenstat.DimensionValue) any {
	if value.Type == tokenstat.ValueTypeInt64 {
		return value.Int64
	}
	return value.String
}

func quotaAlertUserID(
	rule tokenstat.QuotaRule,
	eventDimensions map[tokenstat.DimensionCode]tokenstat.DimensionValue,
) (int64, bool) {
	ruleUser, exists := rule.DimensionValues[tokenstat.DimensionUserID]
	if !exists || (ruleUser.Type != tokenstat.ValueTypeWildcard && ruleUser.Type != tokenstat.ValueTypeInt64) {
		return 0, false
	}
	actualUser, exists := eventDimensions[tokenstat.DimensionUserID]
	if !exists || actualUser.Type != tokenstat.ValueTypeInt64 || actualUser.Int64 <= 0 {
		return 0, false
	}
	if ruleUser.Type == tokenstat.ValueTypeInt64 && ruleUser.Int64 != actualUser.Int64 {
		return 0, false
	}
	return actualUser.Int64, true
}

func setDefaultQuotaAlertService(service *QuotaAlertService) {
	defaultQuotaAlertService.Store(service)
}

func clearDefaultQuotaAlertService(service *QuotaAlertService) {
	if service != nil {
		defaultQuotaAlertService.CompareAndSwap(service, nil)
	}
}

func notifyDefaultQuotaAlertService(
	at time.Time,
	dimensions map[tokenstat.DimensionCode]tokenstat.DimensionValue,
	decisions []tokenstat.QuotaDecision,
) {
	if service := defaultQuotaAlertService.Load(); service != nil {
		service.TryObserveDecisions(at, dimensions, decisions)
	}
}
