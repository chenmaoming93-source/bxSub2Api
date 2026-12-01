//go:build wireinject
// +build wireinject

package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ldapauth"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	tokenstatrepo "github.com/Wei-Shaw/sub2api/internal/repository/tokenstat"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	growthservice "github.com/Wei-Shaw/sub2api/internal/service/growth"
	tokenstat "github.com/Wei-Shaw/sub2api/internal/service/tokenstat"

	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
)

type Application struct {
	Server  *http.Server
	Cleanup func()
}

func initializeApplication(buildInfo handler.BuildInfo) (*Application, error) {
	wire.Build(
		// Infrastructure layer ProviderSets
		config.ProviderSet,

		// Business layer ProviderSets
		repository.ProviderSet,
		service.ProviderSet,
		payment.ProviderSet,
		middleware.ProviderSet,
		handler.ProviderSet,

		// Server layer ProviderSet
		server.ProviderSet,

		// Privacy client factory for OpenAI training opt-out
		providePrivacyClientFactory,

		// BuildInfo provider
		provideServiceBuildInfo,
		provideTokenStatRepository,
		provideCurrentDirtyIdentityReader,
		provideQuotaResetStore,
		provideResetIdentityDiscoveryService,
		provideQuotaResetService,
		provideDynamicTokenStatisticsBootstrap,
		provideExternalProvisioningHandler,

		// Cleanup function provider
		provideCleanup,

		// Application struct
		wire.Struct(new(Application), "Server", "Cleanup"),
	)
	return nil, nil
}

func provideExternalProvisioningHandler(cfg *config.Config, client *ent.Client, users service.UserRepository, keys service.APIKeyRepository, apiKeyService *service.APIKeyService, groups service.ExternalProvisioningGroupLookup, accounts service.AccountRepository) *handler.ExternalProvisioningHandler {
	platformKeys := service.NewPlatformAPIKeyService(keys, apiKeyService)
	var directory service.ExternalProvisioningLDAPDirectory
	if cfg.LDAP.Enabled {
		directory = ldapauth.NewDefaultLDAPDirectory(cfg.LDAP)
	}
	provisioner := service.NewEntUserProvisioningService(client, users, apiKeyService)
	return handler.NewExternalProvisioningHandler(service.NewExternalProvisioningService(users, directory, provisioner, platformKeys, groups, accounts))
}

type dynamicTokenStatisticsBootstrap struct{}

func provideTokenStatRepository(db *sql.DB) *tokenstatrepo.Repository {
	return tokenstatrepo.NewRepository(db)
}

func provideCurrentDirtyIdentityReader(client *redis.Client) *tokenstatrepo.CurrentDirtyIdentityReader {
	return tokenstatrepo.NewCurrentDirtyIdentityReader(client)
}

func provideQuotaResetStore(client *redis.Client, cfg *config.Config) *tokenstatrepo.RedisQuotaResetStore {
	dynamic := cfg.Gateway.DynamicTokenStatistics
	return tokenstatrepo.NewRedisQuotaResetStore(client, dynamic.ShardCount, dynamic.OrphanTTLDays)
}

func provideResetIdentityDiscoveryService(projections *tokenstat.ProjectionAdminService, dirty *tokenstatrepo.CurrentDirtyIdentityReader, aggregates *tokenstatrepo.Repository, cfg *config.Config) (*tokenstat.ResetIdentityDiscoveryService, error) {
	dynamic := cfg.Gateway.DynamicTokenStatistics
	location, err := time.LoadLocation(dynamic.Timezone)
	if err != nil {
		return nil, err
	}
	return tokenstat.NewResetIdentityDiscoveryService(projections, dirty, aggregates, location, dynamic.MySQLBatchSize), nil
}

func provideQuotaResetService(discovery *tokenstat.ResetIdentityDiscoveryService, store *tokenstatrepo.RedisQuotaResetStore, runtime *tokenstat.RuntimeController, projections *tokenstat.ProjectionAdminService, cfg *config.Config, quotaAlerts *service.QuotaAlertRuntime) *tokenstat.QuotaResetService {
	projections.AttachQuotaResetBaselineReader(store)
	reset := tokenstat.NewQuotaResetService(discovery, store, runtime, cfg.Gateway.DynamicTokenStatistics.BatchSize)
	if quotaAlerts != nil {
		reset.SetQuotaAlertClearer(quotaAlerts.Service)
	}
	return reset
}

func provideDynamicTokenStatisticsBootstrap(client *ent.Client, aggregates *tokenstatrepo.Repository, redisClient *redis.Client, cfg *config.Config, projections *tokenstat.ProjectionAdminService, quotaAlerts *service.QuotaAlertRuntime) (*dynamicTokenStatisticsBootstrap, error) {
	if err := projections.RefreshActive(context.Background()); err != nil {
		return nil, err
	}
	dynamic := cfg.Gateway.DynamicTokenStatistics
	if !dynamic.Enabled {
		if cfg.TokenQuotaAlert.Enabled {
			log.Printf("token quota alerts enabled but dynamic token statistics is disabled")
		}
		return &dynamicTokenStatisticsBootstrap{}, nil
	}
	accumulator := tokenstatrepo.NewRedisAccumulator(redisClient, dynamic.ShardCount, dynamic.OrphanTTLDays)
	pipeline, err := tokenstat.NewAsyncPipeline(dynamic.AsyncQueueCapacity, dynamic.WorkerCount, time.Duration(dynamic.RedisTimeoutMS)*time.Millisecond, dynamic.RedisRetryCount, dynamic.Timezone, projections, accumulator)
	if err != nil {
		return nil, err
	}
	if quotaAlerts != nil {
		pipeline.SetUsageObserver(quotaAlerts.Service.TryObserve)
	}
	tokenstat.SetDefaultPipeline(pipeline)
	quotaChecker := tokenstat.NewQuotaChecker(tokenstatrepo.NewQuotaReader(redisClient), dynamic.ShardCount)
	if err := projections.LoadQuotaRules(context.Background(), quotaChecker); err != nil {
		return nil, err
	}
	projections.AttachQuotaChecker(quotaChecker)
	tokenstat.SetDefaultQuotaChecker(quotaChecker)
	totalQuotaTimeout := time.Duration(dynamic.TotalQuotaCheckTimeoutMS) * time.Millisecond
	if totalQuotaTimeout <= 0 {
		totalQuotaTimeout = 300 * time.Millisecond
	}
	tokenstat.SetDefaultQuotaTimeout(totalQuotaTimeout)
	singleQuotaTimeout := time.Duration(dynamic.SingleQuotaCheckTimeoutMS) * time.Millisecond
	if singleQuotaTimeout <= 0 {
		singleQuotaTimeout = 50 * time.Millisecond
	}
	tokenstat.SetDefaultQuotaSingleTimeout(singleQuotaTimeout)
	syncEngine := tokenstatrepo.NewSyncEngine(redisClient, aggregates, dynamic.MySQLBatchSize)
	syncEngine.Start(context.Background(), time.Duration(dynamic.SyncIntervalMinutes)*time.Minute)
	location, err := time.LoadLocation(dynamic.Timezone)
	if err != nil {
		return nil, err
	}
	finalizer := tokenstatrepo.NewPeriodFinalizer(redisClient, aggregates, aggregates, pipeline, syncEngine)
	finalizer.Start(context.Background(), time.Duration(dynamic.FinalizeCheckIntervalMinutes)*time.Minute, location)
	return &dynamicTokenStatisticsBootstrap{}, nil
}

func providePrivacyClientFactory() service.PrivacyClientFactory {
	return repository.CreatePrivacyReqClient
}

func provideServiceBuildInfo(buildInfo handler.BuildInfo) service.BuildInfo {
	return service.BuildInfo{
		Version:   buildInfo.Version,
		BuildType: buildInfo.BuildType,
	}
}

func provideCleanup(
	_ *dynamicTokenStatisticsBootstrap,
	entClient *ent.Client,
	rdb *redis.Client,
	opsMetricsCollector *service.OpsMetricsCollector,
	opsAggregation *service.OpsAggregationService,
	opsAlertEvaluator *service.OpsAlertEvaluatorService,
	opsCleanup *service.OpsCleanupService,
	opsScheduledReport *service.OpsScheduledReportService,
	opsSystemLogSink *service.OpsSystemLogSink,
	schedulerSnapshot *service.SchedulerSnapshotService,
	tokenRefresh *service.TokenRefreshService,
	accountExpiry *service.AccountExpiryService,
	proxyExpiry *service.ProxyExpiryService,
	subscriptionExpiry *service.SubscriptionExpiryService,
	usageCleanup *service.UsageCleanupService,
	observabilityRequestRollup *service.ObservabilityRequestRollupService,
	concurrencyHistory *service.ConcurrencyHistoryService,
	idempotencyCleanup *service.IdempotencyCleanupService,
	pricing *service.PricingService,
	emailQueue *service.EmailQueueService,
	billingCache *service.BillingCacheService,
	usageRecordWorkerPool *service.UsageRecordWorkerPool,
	subscriptionService *service.SubscriptionService,
	oauth *service.OAuthService,
	openaiOAuth *service.OpenAIOAuthService,
	geminiOAuth *service.GeminiOAuthService,
	antigravityOAuth *service.AntigravityOAuthService,
	openAIGateway *service.OpenAIGatewayService,
	scheduledTestRunner *service.ScheduledTestRunnerService,
	modelRouteScheduleRefresher *service.ModelRouteConcurrencyScheduleRefresher,
	backupSvc *service.BackupService,
	paymentOrderExpiry *service.PaymentOrderExpiryService,
	channelMonitorRunner *service.ChannelMonitorRunner,
	quotaFlusher *service.UserPlatformQuotaUsageFlusher,
	growthFulfillment *growthservice.FulfillmentService,
	quotaAlerts *service.QuotaAlertRuntime,
) func() {
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		type cleanupStep struct {
			name string
			fn   func() error
		}

		// 应用层清理步骤可并行执行，基础设施资源（Redis/Ent）最后按顺序关闭。
		parallelSteps := []cleanupStep{
			{"OpsScheduledReportService", func() error {
				if opsScheduledReport != nil {
					opsScheduledReport.Stop()
				}
				return nil
			}},
			{"OpsCleanupService", func() error {
				if opsCleanup != nil {
					opsCleanup.Stop()
				}
				return nil
			}},
			{"OpsSystemLogSink", func() error {
				if opsSystemLogSink != nil {
					opsSystemLogSink.Stop()
				}
				return nil
			}},
			{"OpsAlertEvaluatorService", func() error {
				if opsAlertEvaluator != nil {
					opsAlertEvaluator.Stop()
				}
				return nil
			}},
			{"OpsAggregationService", func() error {
				if opsAggregation != nil {
					opsAggregation.Stop()
				}
				return nil
			}},
			{"OpsMetricsCollector", func() error {
				if opsMetricsCollector != nil {
					opsMetricsCollector.Stop()
				}
				return nil
			}},
			{"SchedulerSnapshotService", func() error {
				if schedulerSnapshot != nil {
					schedulerSnapshot.Stop()
				}
				return nil
			}},
			{"UsageCleanupService", func() error {
				if usageCleanup != nil {
					usageCleanup.Stop()
				}
				return nil
			}},
			{"ObservabilityRequestRollupService", func() error {
				if observabilityRequestRollup != nil {
					observabilityRequestRollup.Stop()
				}
				return nil
			}},
			{"ConcurrencyHistoryService", func() error {
				if concurrencyHistory != nil {
					concurrencyHistory.Stop()
				}
				return nil
			}},
			{"IdempotencyCleanupService", func() error {
				if idempotencyCleanup != nil {
					idempotencyCleanup.Stop()
				}
				return nil
			}},
			{"TokenRefreshService", func() error {
				tokenRefresh.Stop()
				return nil
			}},
			{"AccountExpiryService", func() error {
				accountExpiry.Stop()
				return nil
			}},
			{"ProxyExpiryService", func() error {
				proxyExpiry.Stop()
				return nil
			}},
			{"SubscriptionExpiryService", func() error {
				subscriptionExpiry.Stop()
				return nil
			}},
			{"SubscriptionService", func() error {
				if subscriptionService != nil {
					subscriptionService.Stop()
				}
				return nil
			}},
			{"PricingService", func() error {
				pricing.Stop()
				return nil
			}},
			{"EmailQueueService", func() error {
				emailQueue.Stop()
				return nil
			}},
			{"BillingCacheService", func() error {
				billingCache.Stop()
				return nil
			}},
			{"UsageRecordWorkerPool", func() error {
				if usageRecordWorkerPool != nil {
					usageRecordWorkerPool.Stop()
				}
				return nil
			}},
			{"OAuthService", func() error {
				oauth.Stop()
				return nil
			}},
			{"OpenAIOAuthService", func() error {
				openaiOAuth.Stop()
				return nil
			}},
			{"GeminiOAuthService", func() error {
				geminiOAuth.Stop()
				return nil
			}},
			{"AntigravityOAuthService", func() error {
				antigravityOAuth.Stop()
				return nil
			}},
			{"OpenAIWSPool", func() error {
				if openAIGateway != nil {
					openAIGateway.CloseOpenAIWSPool()
				}
				return nil
			}},
			{"ScheduledTestRunnerService", func() error {
				if scheduledTestRunner != nil {
					scheduledTestRunner.Stop()
				}
				return nil
			}},
			{"ModelRouteConcurrencyScheduleRefresher", func() error {
				if modelRouteScheduleRefresher != nil {
					modelRouteScheduleRefresher.Stop()
				}
				return nil
			}},
			{"BackupService", func() error {
				if backupSvc != nil {
					backupSvc.Stop()
				}
				return nil
			}},
			{"PaymentOrderExpiryService", func() error {
				if paymentOrderExpiry != nil {
					paymentOrderExpiry.Stop()
				}
				return nil
			}},
			{"ChannelMonitorRunner", func() error {
				if channelMonitorRunner != nil {
					channelMonitorRunner.Stop()
				}
				return nil
			}},
			{"UserPlatformQuotaUsageFlusher", func() error {
				if quotaFlusher != nil {
					quotaFlusher.Stop()
				}
				return nil
			}},
			{"GrowthFulfillmentService", func() error {
				if growthFulfillment != nil {
					growthFulfillment.Stop()
				}
				return nil
			}},
			{"QuotaAlertRuntime", func() error {
				if quotaAlerts != nil {
					quotaAlerts.Stop()
				}
				return nil
			}},
		}

		infraSteps := []cleanupStep{
			{"Redis", func() error {
				if rdb == nil {
					return nil
				}
				return rdb.Close()
			}},
			{"Ent", func() error {
				if entClient == nil {
					return nil
				}
				return entClient.Close()
			}},
		}

		runParallel := func(steps []cleanupStep) {
			var wg sync.WaitGroup
			for i := range steps {
				step := steps[i]
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := step.fn(); err != nil {
						log.Printf("[Cleanup] %s failed: %v", step.name, err)
						return
					}
					log.Printf("[Cleanup] %s succeeded", step.name)
				}()
			}
			wg.Wait()
		}

		runSequential := func(steps []cleanupStep) {
			for i := range steps {
				step := steps[i]
				if err := step.fn(); err != nil {
					log.Printf("[Cleanup] %s failed: %v", step.name, err)
					continue
				}
				log.Printf("[Cleanup] %s succeeded", step.name)
			}
		}

		runParallel(parallelSteps)
		runSequential(infraSteps)

		// Check if context timed out
		select {
		case <-ctx.Done():
			log.Printf("[Cleanup] Warning: cleanup timed out after 10 seconds")
		default:
			log.Printf("[Cleanup] All cleanup steps completed")
		}
	}
}
