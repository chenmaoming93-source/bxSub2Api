package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterIntegrationRoutes registers the external provisioning routes.
func RegisterIntegrationRoutes(
	v1 *gin.RouterGroup,
	provHandler *handler.ExternalProvisioningHandler,
	tokenUsageHandler *handler.ExternalTokenUsageHandler,
	sceneAccountUsageHandler *handler.ExternalSceneAccountDailyUsageHandler,
	logIngestHandler *handler.LogIngestHandler,
	tokenQuotaAlertHandler *handler.TokenQuotaAlertHandler,
	provAuth gin.HandlerFunc,
	provHardening gin.HandlerFunc,
	logIngestAuth gin.HandlerFunc,
	logIngestRateLimit gin.HandlerFunc,
	logIngestBodyLimit gin.HandlerFunc,
	tokenQuotaAlertAuth gin.HandlerFunc,
) {
	if provHandler == nil && tokenUsageHandler == nil && sceneAccountUsageHandler == nil &&
		logIngestHandler == nil && tokenQuotaAlertHandler == nil {
		return
	}

	integration := v1.Group("/integrations")
	provisioning := integration.Group("")
	provisioning.Use(provAuth, provHardening)
	{
		if provHandler != nil {
			provisioning.POST("/api-keys/getOrCreate", provHandler.EnsureAPIKey)
			provisioning.POST("/model-routes/list", provHandler.ListGroupModelRoutes)
			provisioning.POST("/model-routes/list-attributes", provHandler.ListGroupModelRoutesWithAttributes)
		}
		if tokenUsageHandler != nil {
			provisioning.POST("/token-usage/query", tokenUsageHandler.Query)
			provisioning.POST("/token-usage/reset", tokenUsageHandler.ResetQuotaUsage)
			provisioning.POST("/token-usage/query/group-api-key/daily", tokenUsageHandler.DailyQuery)
			provisioning.POST("/token-usage/query/group-api-key/daily/csv", tokenUsageHandler.DailyQueryCSV)
			provisioning.POST("/token-usage/query/group-users", tokenUsageHandler.GroupUsers)
		}
		if sceneAccountUsageHandler != nil {
			provisioning.POST("/token-usage/query/scene-account/daily", sceneAccountUsageHandler.QueryDaily)
		}
	}

	if tokenQuotaAlertHandler != nil && tokenQuotaAlertAuth != nil {
		alerts := integration.Group("/token-quota-alerts")
		alerts.Use(tokenQuotaAlertAuth)
		alerts.POST("/claim", tokenQuotaAlertHandler.Claim)
	}

	if logIngestHandler != nil && logIngestAuth != nil {
		logFiles := v1.Group("/integrations/log-files")
		logFiles.Use(logIngestAuth)
		if logIngestRateLimit != nil {
			logFiles.Use(logIngestRateLimit)
		}
		if logIngestBodyLimit != nil {
			logFiles.Use(logIngestBodyLimit)
		}
		logFiles.POST("/ingest", logIngestHandler.Ingest)
	}
}
