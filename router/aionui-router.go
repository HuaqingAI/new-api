package router

import (
	"github.com/QuantumNous/new-api/controller"
	controlleragentplatform "github.com/QuantumNous/new-api/controller/agentplatform"
	controlleraionui "github.com/QuantumNous/new-api/controller/aionui"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func RegisterAionUiRouter(apiRouter *gin.RouterGroup) {
	aionUiRoute := apiRouter.Group("/aionui")
	{
		tunnels := aionUiRoute.Group("/remote-tunnels")
		tunnels.GET("/config", middleware.AionUiDesktopAuth(), controlleraionui.RemoteTunnelConfig)
		tunnels.POST("/leases", middleware.AionUiDesktopAuth(), middleware.UserCriticalRateLimit("remote-tunnel"), controlleraionui.RemoteTunnelCreate)
		tunnels.POST("/leases/:id/renew", middleware.AionUiDesktopAuth(), middleware.UserCriticalRateLimit("remote-tunnel"), controlleraionui.RemoteTunnelRenew)
		tunnels.POST("/leases/:id/revoke", middleware.AionUiDesktopAuth(), middleware.UserCriticalRateLimit("remote-tunnel"), controlleraionui.RemoteTunnelRevoke)
		tunnels.POST("/admin/leases/:id/revoke", middleware.AdminAuth(), middleware.SessionCookieOriginGuard(), middleware.UserCriticalRateLimit("remote-tunnel-admin"), controlleraionui.RemoteTunnelAdminRevoke)
		aionUiRoute.GET("/frp/oidc/.well-known/openid-configuration", controlleraionui.RemoteTunnelDiscovery)
		aionUiRoute.GET("/frp/oidc/jwks", controlleraionui.RemoteTunnelJWKS)
		aionUiRoute.GET("/model-reasoning-policy", middleware.AionUiDesktopAuth(), controlleragentplatform.GetModelReasoningPolicy)
		aionUiRoute.GET("/notifications", middleware.AionUiDesktopAuth(), controlleraionui.ListClientNotifications)
		aionUiRoute.GET("/notifications/:id", middleware.AionUiDesktopAuth(), controlleraionui.GetClientNotification)
		aionUiRoute.GET("/agent-configs", middleware.AionUiDesktopAuth(), controlleraionui.GetAgentConfigs)
		aionUiRoute.GET("/pricing", middleware.AionUiDesktopAuth(), controller.GetAionUiPricing)
		aionUiRoute.GET("/quota-summary", middleware.AionUiDesktopAuth(), controlleraionui.GetQuotaSummary)
		aionUiRoute.GET("/checkin", middleware.AionUiDesktopAuth(), controller.GetCheckinStatus)
		aionUiRoute.POST("/checkin", middleware.AionUiDesktopAuth(), middleware.UserCriticalRateLimit("aionui-checkin"), controller.DoCheckin)
		aionUiRoute.POST("/clients/heartbeat", middleware.AionUiDesktopAuth(), middleware.UserCriticalRateLimit("aionui-client-heartbeat"), controlleraionui.ReportClientHeartbeat)
		aionUiRoute.POST("/client-logs/:date", middleware.AionUiDesktopAuth(), middleware.AionUiClientLogUploadRateLimit(), controlleraionui.UploadClientLogs)
		aionUiRoute.GET("/client-packages/latest", controlleraionui.ListLatestClientPackages)
		aionUiRoute.GET("/client-packages/:id/download", controlleraionui.DownloadClientPackage)
		aionUiRoute.POST("/client-updates/access", middleware.AionUiOptionalDesktopAuth(), controlleraionui.PrepareClientUpdateAccess)
		aionUiRoute.GET("/client-updates/latest.yml", controlleraionui.GetClientUpdateFeed)
		aionUiRoute.GET("/client-updates/latest-mac.yml", controlleraionui.GetClientUpdateFeed)
		aionUiRoute.GET("/client-updates/latest-arm64-mac.yml", controlleraionui.GetClientUpdateFeed)
		aionUiRoute.GET("/client-updates/:version/:file", controlleraionui.DownloadClientUpdateArtifact)

		adminClientPackageRoute := aionUiRoute.Group("/client-packages")
		adminClientPackageRoute.Use(middleware.AdminAuth())
		{
			adminClientPackageRoute.GET("", controlleraionui.AdminListClientPackages)
			adminClientPackageRoute.GET("/:id/download-url", controlleraionui.AdminGetClientPackageDownloadURL)
			adminClientPackageRoute.POST("", controlleraionui.AdminUploadClientPackage)
			adminClientPackageRoute.POST("/uploads/init", controlleraionui.AdminCreateClientPackageUpload)
			adminClientPackageRoute.POST("/uploads/complete", controlleraionui.AdminCompleteClientPackageUpload)
			adminClientPackageRoute.PATCH("/:id/status", controlleraionui.AdminUpdateClientPackageStatus)
			adminClientPackageRoute.GET("/:id/rollout", controlleraionui.AdminGetClientPackageRollout)
			adminClientPackageRoute.PUT("/:id/rollout", controlleraionui.AdminUpdateClientPackageRollout)
			adminClientPackageRoute.DELETE("/:id", controlleraionui.AdminDeleteClientPackage)
		}

		adminClientRoute := aionUiRoute.Group("/clients")
		adminClientRoute.Use(middleware.AdminAuth())
		{
			adminClientRoute.GET("", controlleraionui.AdminListClientInstallations)
		}
	}
}

func RegisterAionUiDesktopAuthRouter(apiRouter *gin.RouterGroup) {
	aionUiRoute := apiRouter.Group("/aionui")
	{
		aionUiRoute.GET("/desktop/login", controlleraionui.DesktopLogin)
		aionUiRoute.POST("/desktop/token", controlleraionui.DesktopToken)
	}
}
