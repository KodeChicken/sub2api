//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestCDKRedeemRoutes_PublicNoJWTAndNilSafe(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Nil handlers must not panic.
	rNil := gin.New()
	RegisterCDKRedeemRoutes(rNil.Group("/api/v1"), nil, nil, nil, nil)
	RegisterCDKRedeemRoutes(rNil.Group("/api/v1"), &handler.Handlers{}, nil, nil, nil)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cdkSvc := service.NewCDKRedeemService(nil, nil, &config.Config{JWT: config.JWTConfig{Secret: "route-test"}}, nil)
	h := &handler.Handlers{
		CDKRedeem: handler.NewCDKRedeemHandler(cdkSvc),
	}

	r := gin.New()
	RegisterCDKRedeemRoutes(r.Group("/api/v1"), h, nil, nil, rdb)

	// Verify /account-checks is rate limited at 6/min and never returns 401.
	for i := 1; i <= cdkRedeemAccountCheckRateLimit; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/cdk-redeem/account-checks", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.10:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code, "attempt %d should reach handler and fail closed with 404", i)
		require.NotEqual(t, http.StatusUnauthorized, w.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/cdk-redeem/account-checks", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.10:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusTooManyRequests, w.Code)

	// Verify /previews rate limit at 30/min on separate IP.
	for i := 1; i <= cdkRedeemPublicOpRateLimit; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/cdk-redeem/previews", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.11:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code, "preview attempt %d", i)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cdk-redeem/previews", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.11:1234"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusTooManyRequests, w.Code)

	// Verify all 15 public routes are registered.
	registered := map[string]bool{}
	for _, rt := range r.Routes() {
		registered[rt.Method+" "+rt.Path] = true
	}
	for _, route := range []string{
		"POST /api/v1/cdk-redeem/previews",
		"POST /api/v1/cdk-redeem/preflights",
		"POST /api/v1/cdk-redeem/redemptions",
		"GET /api/v1/cdk-redeem/redemptions/:id",
		"PUT /api/v1/cdk-redeem/redemptions/:id/account-session",
		"POST /api/v1/cdk-redeem/redemptions/:id/cancellations",
		"GET /api/v1/cdk-redeem/redemptions/:id/invoice",
		"POST /api/v1/cdk-redeem/redemptions/:id/verification-sessions",
		"GET /api/v1/cdk-redeem/redemptions/:id/verification-code",
		"POST /api/v1/cdk-redeem/redemptions/:id/verification-results",
		"POST /api/v1/cdk-redeem/code-queries",
		"POST /api/v1/cdk-redeem/code-batch-queries",
		"POST /api/v1/cdk-redeem/account-checks",
		"POST /api/v1/cdk-redeem/account-invoices",
		"POST /api/v1/cdk-redeem/account-invoices/download",
	} {
		require.True(t, registered[route], "missing route %s", route)
	}

	// Verify /account-invoices/download is rate limited at 10/min on separate IP.
	for i := 1; i <= cdkRedeemInvoiceDownloadRateLimit; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/cdk-redeem/account-invoices/download", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.12:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code, "invoice download attempt %d", i)
		require.NotEqual(t, http.StatusUnauthorized, w.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/cdk-redeem/account-invoices/download", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.12:1234"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusTooManyRequests, w.Code)
}

func TestCDKRedeemAdminRoutes_StepUpAndPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stepUpCalls := 0
	stepUp := middleware.StepUpAuthMiddleware(func(c *gin.Context) {
		stepUpCalls++
		if c.GetHeader("X-Step-Up") != "ok" {
			middleware.AbortWithError(c, http.StatusForbidden, "STEP_UP_REQUIRED", "step-up required")
			return
		}
		c.Next()
	})

	cdkSvc := service.NewCDKRedeemService(nil, nil, &config.Config{JWT: config.JWTConfig{Secret: "adm-route-test"}}, nil)
	h := &handler.Handlers{
		Admin: &handler.AdminHandlers{
			Account:   adminhandler.NewAccountHandler(&scopedRouteAccounts{t: t}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
			CDKRedeem: adminhandler.NewCDKRedeemHandler(cdkSvc),
		},
	}

	keys := &scopedRouteKeys{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(keys)
	readKey, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{
		Name:    "CDK只读",
		Enabled: true,
		Policy:  adminaccess.Policy{GlobalPermissions: []string{"cdk_redeem.config.read"}},
	}, 9)
	require.NoError(t, err)

	users := service.NewUserService(&scopedRouteUsers{}, nil, nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, users, settings, nil)

	r := gin.New()
	RegisterAdminRoutes(r.Group("/api/v1"), h, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), stepUp, nil, nil)

	// Read key allows GET /config without step-up.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/cdk-redeem/config", nil)
	req.Header.Set("x-api-key", readKey)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 0, stepUpCalls)

	// Read key denied on PUT /config and POST /test.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/api/v1/admin/cdk-redeem/config"},
		{http.MethodPost, "/api/v1/admin/cdk-redeem/test"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		req.Header.Set("x-api-key", readKey)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusForbidden, w.Code)
	}

	// Step-up middleware guards PUT /config and POST /test even for authenticated admin.
	rAdmin := gin.New()
	RegisterAdminRoutes(rAdmin.Group("/api/v1"), h, middleware.AdminAuthMiddleware(func(c *gin.Context) { c.Next() }), middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), stepUp, nil, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/api/v1/admin/cdk-redeem/config"},
		{http.MethodPost, "/api/v1/admin/cdk-redeem/test"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		rAdmin.ServeHTTP(w, req)
		require.Equal(t, http.StatusForbidden, w.Code)
		require.Contains(t, w.Body.String(), "STEP_UP_REQUIRED")
	}
	require.Equal(t, 2, stepUpCalls)
}
