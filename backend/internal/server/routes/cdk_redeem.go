package routes

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

const (
	cdkRedeemAccountCheckRateLimit    = 6
	cdkRedeemInvoiceDownloadRateLimit = 10
	cdkRedeemPublicOpRateLimit        = 30
	cdkRedeemRateLimitWindow          = time.Minute
)

// RegisterCDKRedeemRoutes registers the public stateless white-label CDK redemption endpoints.
// These routes intentionally do NOT attach JWTAuthMiddleware; order-scoped endpoints are guarded
// by HMAC capability tokens (X-CDK-Order-Token) verified in CDKRedeemService.
func RegisterCDKRedeemRoutes(
	v1 *gin.RouterGroup,
	h *handler.Handlers,
	settingService *service.SettingService,
	panelRateLimiter *middleware.PanelRateLimiter,
	redisClient *redis.Client,
) {
	if h == nil || h.CDKRedeem == nil {
		return
	}
	_ = settingService

	cdk := v1.Group("/cdk-redeem")
	if panelRateLimiter != nil {
		cdk.Use(panelRateLimiter.PublicIP())
	}

	limit := func(key string, max int) gin.HandlerFunc {
		if redisClient == nil {
			return func(c *gin.Context) { c.Next() }
		}
		return ratelimit.NewRateLimiter(redisClient).Limit(key, max, cdkRedeemRateLimitWindow)
	}

	{
		cdk.POST("/previews", limit("cdk-redeem-previews", cdkRedeemPublicOpRateLimit), h.CDKRedeem.Preview)
		cdk.POST("/preflights", limit("cdk-redeem-preflights", cdkRedeemPublicOpRateLimit), h.CDKRedeem.Preflight)
		cdk.POST("/redemptions", limit("cdk-redeem-redemptions", cdkRedeemPublicOpRateLimit), h.CDKRedeem.SubmitRedemption)
		cdk.GET("/redemptions/:id", h.CDKRedeem.GetRedemption)
		cdk.PUT("/redemptions/:id/account-session", h.CDKRedeem.RefreshAccountSession)
		cdk.POST("/redemptions/:id/cancellations", h.CDKRedeem.CancelRedemption)
		cdk.GET("/redemptions/:id/invoice", h.CDKRedeem.GetInvoice)
		cdk.POST("/redemptions/:id/verification-sessions", h.CDKRedeem.CreateVerificationSession)
		cdk.GET("/redemptions/:id/verification-code", h.CDKRedeem.GetVerificationCode)
		cdk.POST("/redemptions/:id/verification-results", h.CDKRedeem.SubmitVerificationResult)
		cdk.POST("/code-queries", limit("cdk-redeem-code-queries", cdkRedeemPublicOpRateLimit), h.CDKRedeem.QueryCode)
		cdk.POST("/code-batch-queries", limit("cdk-redeem-code-batch-queries", cdkRedeemPublicOpRateLimit), h.CDKRedeem.BatchQueryCodes)
		cdk.POST("/account-checks", limit("cdk-redeem-account-check", cdkRedeemAccountCheckRateLimit), h.CDKRedeem.CheckAccount)
		cdk.POST("/account-invoices", limit("cdk-redeem-account-invoices", cdkRedeemAccountCheckRateLimit), h.CDKRedeem.ListAccountInvoices)
		cdk.POST("/account-invoices/download", limit("cdk-redeem-account-invoice-download", cdkRedeemInvoiceDownloadRateLimit), h.CDKRedeem.DownloadAccountInvoice)
	}
}
