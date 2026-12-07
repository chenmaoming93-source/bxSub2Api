package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service/tokenstat"
	"github.com/stretchr/testify/require"
)

type quotaAlertPipelineSource struct{}

func (quotaAlertPipelineSource) ActiveProjections() []tokenstat.ProjectionDefinition {
	return []tokenstat.ProjectionDefinition{{
		ID: 1, DimensionCodes: []tokenstat.DimensionCode{tokenstat.DimensionUserID},
		MetricCodes: []tokenstat.MetricCode{tokenstat.MetricTotalTokens},
	}}
}

type quotaAlertPipelineWriter struct{}

func (quotaAlertPipelineWriter) Add(context.Context, []tokenstat.AccountingOperation) error {
	return nil
}

type quotaAlertFixedReader struct{ used int64 }

func (r quotaAlertFixedReader) Read(context.Context, string, string) (int64, error) {
	return r.used, nil
}

type quotaAlertStoreStub struct {
	mu          sync.Mutex
	alerts      []TokenQuotaAlert
	active      map[string]int
	nextID      int64
	insertCalls atomic.Int64
	failInsert  bool
}

func newQuotaAlertStoreStub() *quotaAlertStoreStub {
	return &quotaAlertStoreStub{active: make(map[string]int)}
}

func (s *quotaAlertStoreStub) InsertIfNoActive(_ context.Context, alert TokenQuotaAlert) (bool, error) {
	s.insertCalls.Add(1)
	if s.failInsert {
		return false, errors.New("database unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireMatchingLocked(alert.ActiveKey, alert.CreatedAt)
	if _, exists := s.active[alert.ActiveKey]; exists {
		return false, nil
	}
	s.nextID++
	alert.ID = s.nextID
	s.alerts = append(s.alerts, alert)
	s.active[alert.ActiveKey] = len(s.alerts) - 1
	return true, nil
}

func (s *quotaAlertStoreStub) ClaimPending(_ context.Context, limit int, ttl time.Duration, now time.Time) ([]TokenQuotaAlert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireAllClaimedLocked(now)
	out := make([]TokenQuotaAlert, 0, limit)
	for index := range s.alerts {
		if s.alerts[index].Status != TokenQuotaAlertStatusPending {
			continue
		}
		if len(out) == limit {
			break
		}
		claimedAt := now
		expiresAt := now.Add(ttl)
		s.alerts[index].Status = TokenQuotaAlertStatusClaimed
		s.alerts[index].ClaimedAt = &claimedAt
		s.alerts[index].ExpiresAt = &expiresAt
		out = append(out, s.alerts[index])
	}
	return out, nil
}

func (s *quotaAlertStoreStub) ResolveActive(_ context.Context, userID int64, ruleIDs []int64, periodType tokenstat.PeriodType, periodStart time.Time, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rules := make(map[int64]struct{}, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		rules[ruleID] = struct{}{}
	}
	for index := range s.alerts {
		alert := &s.alerts[index]
		if _, ok := rules[alert.RuleID]; !ok || alert.UserID != userID || alert.PeriodType != string(periodType) ||
			!alert.PeriodStart.Equal(periodStart) ||
			(alert.Status != TokenQuotaAlertStatusPending && alert.Status != TokenQuotaAlertStatusClaimed) {
			continue
		}
		alert.Status = TokenQuotaAlertStatusResolved
		alert.ResolvedAt = quotaAlertTimePtr(now)
		delete(s.active, alert.ActiveKey)
		alert.ActiveKey = ""
	}
	return nil
}

func (s *quotaAlertStoreStub) expireMatchingLocked(activeKey string, now time.Time) {
	index, ok := s.active[activeKey]
	if !ok {
		return
	}
	alert := &s.alerts[index]
	if alert.Status == TokenQuotaAlertStatusClaimed && alert.ExpiresAt != nil && !alert.ExpiresAt.After(now) {
		alert.Status = TokenQuotaAlertStatusExpired
		alert.ExpiredAt = quotaAlertTimePtr(now)
		alert.ActiveKey = ""
		delete(s.active, activeKey)
	}
}

func (s *quotaAlertStoreStub) expireAllClaimedLocked(now time.Time) {
	for key, index := range s.active {
		alert := &s.alerts[index]
		if alert.Status == TokenQuotaAlertStatusClaimed && alert.ExpiresAt != nil && !alert.ExpiresAt.After(now) {
			alert.Status = TokenQuotaAlertStatusExpired
			alert.ExpiredAt = quotaAlertTimePtr(now)
			alert.ActiveKey = ""
			delete(s.active, key)
		}
	}
}

func (s *quotaAlertStoreStub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.alerts)
}

func (s *quotaAlertStoreStub) snapshot() []TokenQuotaAlert {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]TokenQuotaAlert(nil), s.alerts...)
}

func quotaAlertTimePtr(value time.Time) *time.Time { return &value }

func newQuotaAlertServiceForTest(t *testing.T, store QuotaAlertStore, threshold float64) *QuotaAlertService {
	t.Helper()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			DynamicTokenStatistics: config.GatewayDynamicTokenStatisticsConfig{Timezone: "Asia/Shanghai"},
		},
		TokenQuotaAlert: config.TokenQuotaAlertConfig{
			Enabled: true, RemainingPercentThreshold: threshold,
			QueueSize: 16, WorkerCount: 1, DedupeTTLSeconds: 1800,
			MaxClaimLimit: 100, DefaultClaimedTTLSeconds: 1800,
		},
	}
	return NewQuotaAlertService(cfg, store)
}

func quotaAlertTestEvent() tokenstat.UsageEvent {
	at := time.Date(2026, 11, 30, 10, 20, 0, 0, time.FixedZone("CST", 8*60*60))
	return tokenstat.UsageEvent{
		OccurredAt: at,
		Dimensions: map[tokenstat.DimensionCode]tokenstat.DimensionValue{
			tokenstat.DimensionUserID:  tokenstat.Int64Value(42),
			tokenstat.DimensionGroupID: tokenstat.Int64Value(7),
		},
		Metrics: map[tokenstat.MetricCode]int64{tokenstat.MetricTotalTokens: 800},
	}
}

func quotaAlertTestDecision(used, limit int64) tokenstat.QuotaDecision {
	at := time.Date(2026, 11, 30, 10, 20, 0, 0, time.FixedZone("CST", 8*60*60))
	period := tokenstat.NaturalPeriods(at, at.Location())[0]
	return tokenstat.QuotaDecision{
		RuleID: 18, Used: used, Limit: limit,
		Rule: tokenstat.QuotaRule{
			ID: 18, Name: "daily-user", ProjectionID: 7,
			DimensionCodes: []tokenstat.DimensionCode{tokenstat.DimensionUserID, tokenstat.DimensionGroupID},
			DimensionValues: map[tokenstat.DimensionCode]tokenstat.DimensionValue{
				tokenstat.DimensionUserID:  tokenstat.Int64Value(42),
				tokenstat.DimensionGroupID: tokenstat.WildcardValue(),
			},
			MetricCode: tokenstat.MetricTotalTokens, PeriodType: tokenstat.PeriodDay,
			LimitValue: limit, Mode: tokenstat.QuotaModeEnforce,
		},
		Period: period,
	}
}

func TestQuotaAlertThresholdUsesRemainingPercent(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	event := quotaAlertTestEvent()
	ctx := context.Background()

	svc.evaluateDecision(ctx, event, quotaAlertTestDecision(799, 1000))
	require.Zero(t, store.count())

	svc.evaluateDecision(ctx, event, quotaAlertTestDecision(800, 1000))
	require.Equal(t, 1, store.count())
}

func TestQuotaAlertPersistsActualDimensionsAndQuota(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)

	svc.evaluateDecision(context.Background(), quotaAlertTestEvent(), quotaAlertTestDecision(850, 1000))
	alerts := store.snapshot()
	require.Len(t, alerts, 1)
	alert := alerts[0]
	require.Equal(t, TokenQuotaAlertStatusPending, alert.Status)
	require.Equal(t, int64(42), alert.UserID)
	require.Equal(t, int64(18), alert.RuleID)
	require.Equal(t, string(tokenstat.PeriodDay), alert.PeriodType)
	require.Equal(t, int64(7), alert.Dimensions["group_id"])
	require.Equal(t, int64(150), alert.QuotaRemaining)
	require.InDelta(t, 15, alert.RemainingPercent, 0.001)
}

func TestQuotaAlertDeduplicatesConcurrentEvaluations(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	event := quotaAlertTestEvent()
	decision := quotaAlertTestDecision(850, 1000)

	var wait sync.WaitGroup
	for i := 0; i < 20; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			svc.evaluateDecision(context.Background(), event, decision)
		}()
	}
	wait.Wait()
	require.Equal(t, 1, store.count())
	require.Equal(t, int64(20), store.insertCalls.Load())
}

func TestQuotaAlertCanRetriggerAfterClaimExpiry(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	event := quotaAlertTestEvent()
	decision := quotaAlertTestDecision(850, 1000)

	svc.evaluateDecision(context.Background(), event, decision)
	_, err := svc.Claim(context.Background(), 10, time.Minute)
	require.NoError(t, err)

	store.mu.Lock()
	store.alerts[0].ExpiresAt = quotaAlertTimePtr(time.Now().UTC().Add(-time.Second))
	store.mu.Unlock()
	svc.evaluateDecision(context.Background(), event, decision)

	require.Equal(t, 2, store.count())
	alerts := store.snapshot()
	require.Equal(t, TokenQuotaAlertStatusExpired, alerts[0].Status)
	require.Equal(t, TokenQuotaAlertStatusPending, alerts[1].Status)
}

func TestQuotaAlertCanRetriggerImmediatelyAfterReset(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	event := quotaAlertTestEvent()
	decision := quotaAlertTestDecision(850, 1000)

	svc.evaluateDecision(context.Background(), event, decision)
	require.Equal(t, 1, store.count())
	require.NoError(t, svc.ClearQuotaAlerts(
		context.Background(), 42, []int64{decision.Rule.ID}, decision.Period.Type, decision.Period.Start,
	))
	svc.evaluateDecision(context.Background(), event, decision)

	require.Equal(t, 2, store.count())
	alerts := store.snapshot()
	require.Equal(t, TokenQuotaAlertStatusResolved, alerts[0].Status)
	require.Equal(t, TokenQuotaAlertStatusPending, alerts[1].Status)
}

func TestQuotaAlertSupportsWildcardUserRulesPerActualUser(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	decision := quotaAlertTestDecision(850, 1000)
	decision.Rule.DimensionValues[tokenstat.DimensionUserID] = tokenstat.WildcardValue()

	first := quotaAlertTestEvent()
	svc.evaluateDecision(context.Background(), first, decision)
	second := first
	second.Dimensions = map[tokenstat.DimensionCode]tokenstat.DimensionValue{
		tokenstat.DimensionUserID:  tokenstat.Int64Value(43),
		tokenstat.DimensionGroupID: tokenstat.Int64Value(7),
	}
	svc.evaluateDecision(context.Background(), second, decision)

	alerts := store.snapshot()
	require.Len(t, alerts, 2)
	require.Equal(t, int64(42), alerts[0].UserID)
	require.Equal(t, int64(43), alerts[1].UserID)
	require.NotEqual(t, alerts[0].ActiveKey, alerts[1].ActiveKey)

	require.NoError(t, svc.ClearQuotaAlerts(
		context.Background(), 42, []int64{decision.Rule.ID}, decision.Period.Type, decision.Period.Start,
	))
	alerts = store.snapshot()
	require.Equal(t, TokenQuotaAlertStatusResolved, alerts[0].Status)
	require.Equal(t, TokenQuotaAlertStatusPending, alerts[1].Status)
}

func TestQuotaAlertEvaluatesDailyWeeklyMonthlySeparately(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	event := quotaAlertTestEvent()
	periods := tokenstat.NaturalPeriods(event.OccurredAt, event.OccurredAt.Location())
	for index, periodType := range []tokenstat.PeriodType{
		tokenstat.PeriodDay, tokenstat.PeriodWeek, tokenstat.PeriodMonth,
	} {
		decision := quotaAlertTestDecision(850, 1000)
		decision.Rule.ID += int64(index)
		decision.Rule.PeriodType = periodType
		decision.Period = periods[index]
		svc.evaluateDecision(context.Background(), event, decision)
	}
	require.Equal(t, 3, store.count())
}

func TestQuotaAlertSkipsObserveRulesAndMissingUserDimension(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	event := quotaAlertTestEvent()

	observe := quotaAlertTestDecision(850, 1000)
	observe.Rule.Mode = tokenstat.QuotaModeObserve
	svc.evaluateDecision(context.Background(), event, observe)

	noUser := quotaAlertTestDecision(850, 1000)
	noUser.Rule.DimensionCodes = []tokenstat.DimensionCode{tokenstat.DimensionGroupID}
	delete(noUser.Rule.DimensionValues, tokenstat.DimensionUserID)
	svc.evaluateDecision(context.Background(), event, noUser)

	require.Zero(t, store.count())
}

func TestQuotaAlertStoreFailureIsFailOpen(t *testing.T) {
	store := newQuotaAlertStoreStub()
	store.failInsert = true
	svc := newQuotaAlertServiceForTest(t, store, 20)

	require.NotPanics(t, func() {
		svc.evaluateDecision(context.Background(), quotaAlertTestEvent(), quotaAlertTestDecision(850, 1000))
	})
	require.Zero(t, store.count())
	require.Equal(t, int64(1), store.insertCalls.Load())
}

func TestQuotaAlertDisabledRuntimeDoesNotEvaluate(t *testing.T) {
	store := newQuotaAlertStoreStub()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			DynamicTokenStatistics: config.GatewayDynamicTokenStatisticsConfig{Timezone: "Asia/Shanghai"},
		},
		TokenQuotaAlert: config.TokenQuotaAlertConfig{Enabled: false, QueueSize: 8, WorkerCount: 1},
	}
	runtime := NewQuotaAlertRuntime(cfg, store)
	t.Cleanup(runtime.Stop)
	runtime.Service.TryObserve(quotaAlertTestEvent())
	time.Sleep(20 * time.Millisecond)
	require.Zero(t, store.insertCalls.Load())
}

func TestQuotaAlertPreflightRejectionEnqueuesAlertWithoutUsageWrite(t *testing.T) {
	store := newQuotaAlertStoreStub()
	svc := newQuotaAlertServiceForTest(t, store, 20)
	decision := quotaAlertTestDecision(1000, 1000)
	decision.Exceeded = true
	decision.Enforced = true
	checker := tokenstat.NewQuotaChecker(quotaAlertFixedReader{used: 1000}, 1)
	checker.ReplaceRules([]tokenstat.QuotaRule{decision.Rule})
	tokenstat.SetDefaultQuotaChecker(checker)
	t.Cleanup(func() { tokenstat.SetDefaultQuotaChecker(nil) })
	svc.checkQuota = func(context.Context, time.Time, map[tokenstat.DimensionCode]tokenstat.DimensionValue) []tokenstat.QuotaDecision {
		return []tokenstat.QuotaDecision{decision}
	}
	setDefaultQuotaAlertService(svc)
	svc.Start()
	t.Cleanup(func() {
		clearDefaultQuotaAlertService(svc)
		svc.Stop()
	})

	err := checkDynamicTokenQuota(context.Background(), quotaAlertTestEvent().Dimensions)
	require.ErrorIs(t, err, ErrDynamicTokenQuotaExceeded)
	require.Eventually(t, func() bool { return store.count() == 1 }, 2*time.Second, 10*time.Millisecond)
	alerts := store.snapshot()
	require.Equal(t, TokenQuotaAlertStatusPending, alerts[0].Status)
	require.Zero(t, alerts[0].QuotaRemaining)
}

func TestQuotaAlertEndToEndPipelineClaimResetAndRetrigger(t *testing.T) {
	store := newQuotaAlertStoreStub()
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			DynamicTokenStatistics: config.GatewayDynamicTokenStatisticsConfig{Timezone: "Asia/Shanghai"},
		},
		TokenQuotaAlert: config.TokenQuotaAlertConfig{
			Enabled: true, RemainingPercentThreshold: 20,
			QueueSize: 8, WorkerCount: 1, DedupeTTLSeconds: 1800,
			MaxClaimLimit: 100, DefaultClaimedTTLSeconds: 1800,
		},
	}
	alerts := NewQuotaAlertRuntime(cfg, store)
	t.Cleanup(alerts.Stop)

	event := quotaAlertTestEvent()
	decision := quotaAlertTestDecision(850, 1000)
	alerts.Service.checkQuota = func(context.Context, time.Time, map[tokenstat.DimensionCode]tokenstat.DimensionValue) []tokenstat.QuotaDecision {
		return []tokenstat.QuotaDecision{decision}
	}
	pipeline, err := tokenstat.NewAsyncPipeline(2, 1, time.Second, 0, "Asia/Shanghai", quotaAlertPipelineSource{}, quotaAlertPipelineWriter{})
	require.NoError(t, err)
	t.Cleanup(pipeline.Close)
	pipeline.SetUsageObserver(alerts.Service.TryObserve)

	require.True(t, pipeline.TryEnqueue(event))
	require.Eventually(t, func() bool { return store.count() == 1 }, 2*time.Second, 10*time.Millisecond)

	claimed, err := alerts.Service.Claim(context.Background(), 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, int64(42), claimed[0].UserID)

	require.NoError(t, alerts.Service.ClearQuotaAlerts(context.Background(), 42, []int64{decision.Rule.ID}, decision.Period.Type, decision.Period.Start))
	require.True(t, pipeline.TryEnqueue(event))
	require.Eventually(t, func() bool { return store.count() == 2 }, 2*time.Second, 10*time.Millisecond)
	alertsSnapshot := store.snapshot()
	require.Equal(t, TokenQuotaAlertStatusResolved, alertsSnapshot[0].Status)
	require.Equal(t, TokenQuotaAlertStatusPending, alertsSnapshot[1].Status)
	require.NotEqual(t, alertsSnapshot[0].EventID, alertsSnapshot[1].EventID)
}
