//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubCDKSettingRepo struct {
	data map[string]string
}

func (r *stubCDKSettingRepo) Get(_ context.Context, key string) (*service.Setting, error) {
	v, ok := r.data[key]
	if !ok {
		return nil, service.ErrSettingNotFound
	}
	return &service.Setting{Key: key, Value: v}, nil
}

func (r *stubCDKSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	v, ok := r.data[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return v, nil
}

func (r *stubCDKSettingRepo) Set(_ context.Context, key, value string) error {
	r.data[key] = value
	return nil
}

func (r *stubCDKSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[k] = r.data[k]
	}
	return out, nil
}

func (r *stubCDKSettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.data[k] = v
	}
	return nil
}

func (r *stubCDKSettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	return r.data, nil
}

func (r *stubCDKSettingRepo) Delete(_ context.Context, key string) error {
	delete(r.data, key)
	return nil
}

type stubCDKEncryptor struct{}

func (stubCDKEncryptor) Encrypt(plain string) (string, error) { return "enc:" + plain, nil }
func (stubCDKEncryptor) Decrypt(cipher string) (string, error) {
	if !strings.HasPrefix(cipher, "enc:") {
		return "", errors.New("bad ciphertext")
	}
	return strings.TrimPrefix(cipher, "enc:"), nil
}

func newCDKHandlerRouter(t *testing.T, handlerFn http.HandlerFunc) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(handlerFn)
	t.Cleanup(srv.Close)

	repo := &stubCDKSettingRepo{data: map[string]string{
		service.SettingKeyCDKRedeemEnabled:         "true",
		service.SettingKeyCDKRedeemAPIBaseURL:      srv.URL + "/api/v1",
		service.SettingKeyCDKRedeemAPIKeyEncrypted: "enc:cdk_live_test",
	}}
	svc := service.NewCDKRedeemService(repo, stubCDKEncryptor{}, &config.Config{JWT: config.JWTConfig{Secret: "handler-test-secret"}}, nil).
		WithAllowInsecureLocalForTest()
	h := NewCDKRedeemHandler(svc)

	r := gin.New()
	g := r.Group("/api/v1/cdk-redeem")
	g.POST("/previews", h.Preview)
	g.POST("/preflights", h.Preflight)
	g.POST("/redemptions", h.SubmitRedemption)
	g.GET("/redemptions/:id", h.GetRedemption)
	g.PUT("/redemptions/:id/account-session", h.RefreshAccountSession)
	g.POST("/redemptions/:id/cancellations", h.CancelRedemption)
	g.GET("/redemptions/:id/invoice", h.GetInvoice)
	g.POST("/redemptions/:id/verification-sessions", h.CreateVerificationSession)
	g.GET("/redemptions/:id/verification-code", h.GetVerificationCode)
	g.POST("/redemptions/:id/verification-results", h.SubmitVerificationResult)
	g.POST("/code-queries", h.QueryCode)
	g.POST("/code-batch-queries", h.BatchQueryCodes)
	g.POST("/account-checks", h.CheckAccount)
	g.POST("/account-invoices", h.ListAccountInvoices)
	g.POST("/account-invoices/download", h.DownloadAccountInvoice)
	return r
}

func doCDKReq(r *gin.Engine, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCDKRedeemHandler_AllEndpointsAndGuards(t *testing.T) {
	r := newCDKHandlerRouter(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.Method + " " + req.URL.Path {
		case "POST /api/v1/redemptions/previews":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"redemption_token":"rt_1","credential_type":"cdk","title":"Plus cdki.link"}}`))
		case "POST /api/v1/redemptions/preflights":
			w.Header().Set("Retry-After", "9")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"status":"pricing","quote":{"amount":100}}}`))
		case "POST /api/v1/redemptions":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"queued","required_action":{"type":"payment_verification","url":"https://cdki.link/x"}}}`))
		case "GET /api/v1/redemptions/ord_1":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"processing"}}`))
		case "PUT /api/v1/redemptions/ord_1/account-session":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"processing","version":2}}`))
		case "POST /api/v1/redemptions/ord_1/cancellations":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"cancelling"}}`))
		case "GET /api/v1/redemptions/ord_1/invoice":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"inv_1","order_id":"ord_1","invoice_number":"INV-1","url":"https://cdki.link/inv"}}`))
		case "POST /api/v1/redemptions/ord_1/verification-sessions":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"provider":"stripe","publishable_key":"pk_1","client_secret":"cs_1"}}`))
		case "GET /api/v1/redemptions/ord_1/verification-code":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"CODE_NOT_FOUND","message":"pending"}}`))
		case "POST /api/v1/redemptions/ord_1/verification-results":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"completed"}}`))
		case "POST /api/v1/code-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"cdk_code":"CDK-1","status":"used","used":true,"order":{"id":"ord_1","status":"completed"}}}`))
		case "POST /api/v1/code-batch-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"total":1,"max":100,"results":[{"cdk_code":"CDK-1","status":"unused"}]}}`))
		case "POST /api/v1/account-checks":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"account_email":"u@example.com","account_status":"active","current_plan":"free","plus_50_percent_discount":{"eligible":false,"percent_off":0,"reason":"none"},"upgrade":{"eligible":true,"reason":"ok","plans":[]}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// 1. Preview
	w := doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/previews", `{"code":"CDK-1"}`, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotContains(t, strings.ToLower(w.Body.String()), "cdki")

	// 2. Preflight sets Retry-After header
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/preflights", `{"redemption_token":"rt_1","session":{"accessToken":"t"}}`, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "9", w.Header().Get("Retry-After"))
	require.NotContains(t, w.Body.String(), `"quote"`)

	// 3. Submit validation: missing preflight_token, missing client_request_id, bad state & bad idempotency key
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions", `{"client_request_id":"client-req-1"}`, map[string]string{"Idempotency-Key": "idem-123456"})
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "INVALID_PREFLIGHT_TOKEN")

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions", `{"preflight_token":"pf_1"}`, map[string]string{"Idempotency-Key": "idem-123456"})
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "INVALID_CLIENT_REQUEST_ID")

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions", `{"preflight_token":"pf_1","client_request_id":"client-req-1","billing_address":{"state":"NY"}}`, map[string]string{"Idempotency-Key": "idem-123456"})
	require.Equal(t, http.StatusBadRequest, w.Code)

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions", `{"preflight_token":"pf_1","client_request_id":"client-req-1"}`, map[string]string{"Idempotency-Key": "tiny"})
	require.Equal(t, http.StatusBadRequest, w.Code)

	// 3b. Submit success (202 nested { order, order_token })
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions", `{"preflight_token":"pf_1","client_request_id":"client-req-1","billing_address":{"state":"DE"}}`, map[string]string{"Idempotency-Key": "idem-123456"})
	require.Equal(t, http.StatusAccepted, w.Code)
	require.NotContains(t, w.Body.String(), `"url"`)
	var submitEnv struct {
		Data struct {
			Order      map[string]any `json:"order"`
			OrderToken string         `json:"order_token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &submitEnv))
	require.Equal(t, "ord_1", submitEnv.Data.Order["id"])
	require.NotEmpty(t, submitEnv.Data.OrderToken)
	tokHdr := map[string]string{"X-CDK-Order-Token": submitEnv.Data.OrderToken}
	tokIdemHdr := map[string]string{"X-CDK-Order-Token": submitEnv.Data.OrderToken, "Idempotency-Key": "idem-999999"}

	// 4. Missing/invalid order token returns 403 (never 401)
	w = doCDKReq(r, http.MethodGet, "/api/v1/cdk-redeem/redemptions/ord_1", "", nil)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), "CDK_ORDER_TOKEN_INVALID")

	// 4b-10. Order-scoped routes
	w = doCDKReq(r, http.MethodGet, "/api/v1/cdk-redeem/redemptions/ord_1", "", tokHdr)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"order"`)

	w = doCDKReq(r, http.MethodPut, "/api/v1/cdk-redeem/redemptions/ord_1/account-session", `{"session":{"accessToken":"new"}}`, tokIdemHdr)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"order"`)

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions/ord_1/cancellations", "", tokIdemHdr)
	require.Equal(t, http.StatusAccepted, w.Code)
	require.Contains(t, w.Body.String(), `"order"`)

	w = doCDKReq(r, http.MethodGet, "/api/v1/cdk-redeem/redemptions/ord_1/invoice", "", tokHdr)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"invoice"`)
	require.NotContains(t, w.Body.String(), `"url"`)

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions/ord_1/verification-sessions", "", tokHdr)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"client_secret":"cs_1"`)

	w = doCDKReq(r, http.MethodGet, "/api/v1/cdk-redeem/redemptions/ord_1/verification-code", "", tokHdr)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"available":false`)

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/redemptions/ord_1/verification-results", "", tokHdr)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"order"`)

	// 11. Code query returns { lookup, order_token }
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/code-queries", `{"code":"CDK-1"}`, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"lookup"`)
	require.Contains(t, w.Body.String(), `"order_token"`)

	// 12. Batch query enforces 1..100
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/code-batch-queries", `{"codes":[]}`, nil)
	require.Equal(t, http.StatusBadRequest, w.Code)
	codes := make([]string, 101)
	for i := range codes {
		codes[i] = fmt.Sprintf(`"C%d"`, i)
	}
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/code-batch-queries", `{"codes":[`+strings.Join(codes, ",")+`]}`, nil)
	require.Equal(t, http.StatusBadRequest, w.Code)
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/code-batch-queries", `{"codes":["CDK-1"]}`, nil)
	require.Equal(t, http.StatusOK, w.Code)

	// 13. Account check
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/account-checks", `{"session":{"accessToken":"t"}}`, nil)
	require.Equal(t, http.StatusOK, w.Code)

	// 14-15. Account invoice routes reject invalid session with 400 (never 401)
	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/account-invoices", `{"session":{}}`, nil)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "SESSION_TOKEN_INVALID")

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/account-invoices/download", `{"session":{},"invoice_id":"in_1"}`, nil)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Contains(t, w.Body.String(), "SESSION_TOKEN_INVALID")
}

func TestCDKRedeemHandler_UpstreamErrorsNeverReturn401AndPropagateRetryAfter(t *testing.T) {
	r := newCDKHandlerRouter(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.URL.Path == "/api/v1/code-queries" {
			w.Header().Set("Retry-After", "21")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"RATE_LIMITED","message":"cdki.link rate limit"},"request_id":"req_9"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"UNAUTHORIZED","message":"bad key"},"request_id":"req_10"}`))
	})

	w := doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/previews", `{"code":"CDK-1"}`, nil)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), "CDK_UPSTREAM_UNAVAILABLE")

	w = doCDKReq(r, http.MethodPost, "/api/v1/cdk-redeem/code-queries", `{"code":"CDK-1"}`, nil)
	require.Equal(t, http.StatusTooManyRequests, w.Code)
	require.Equal(t, "21", w.Header().Get("Retry-After"))
	require.Contains(t, w.Body.String(), `"retry_after":"21"`)
	require.NotContains(t, strings.ToLower(w.Body.String()), "cdki")
	require.NotContains(t, w.Body.String(), "req_9")
}
