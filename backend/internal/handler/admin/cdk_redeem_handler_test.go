//go:build unit

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubAdminCDKRepo struct {
	data map[string]string
}

func (r *stubAdminCDKRepo) Get(_ context.Context, key string) (*service.Setting, error) {
	v, ok := r.data[key]
	if !ok {
		return nil, service.ErrSettingNotFound
	}
	return &service.Setting{Key: key, Value: v}, nil
}

func (r *stubAdminCDKRepo) GetValue(_ context.Context, key string) (string, error) {
	v, ok := r.data[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return v, nil
}

func (r *stubAdminCDKRepo) Set(_ context.Context, key, value string) error {
	r.data[key] = value
	return nil
}

func (r *stubAdminCDKRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[k] = r.data[k]
	}
	return out, nil
}

func (r *stubAdminCDKRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.data[k] = v
	}
	return nil
}

func (r *stubAdminCDKRepo) GetAll(_ context.Context) (map[string]string, error) { return r.data, nil }
func (r *stubAdminCDKRepo) Delete(_ context.Context, key string) error           { delete(r.data, key); return nil }

type stubAdminCDKEncryptor struct{}

func (stubAdminCDKEncryptor) Encrypt(plain string) (string, error) { return "enc:" + plain, nil }
func (stubAdminCDKEncryptor) Decrypt(cipher string) (string, error) {
	if !strings.HasPrefix(cipher, "enc:") {
		return "", errors.New("bad cipher")
	}
	return strings.TrimPrefix(cipher, "enc:"), nil
}

func TestAdminCDKRedeemHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/application" && r.Header.Get("Authorization") == "Bearer cdk_live_12345678" {
			_, _ = w.Write([]byte(`{"ok":true,"data":{"name":"App","enabled":true,"scopes":["redeem:write"],"rpm":100,"ip_allowlist":["1.1.1.1"]}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"UNAUTHORIZED","message":"bad key"}}`))
	}))
	defer srv.Close()

	repo := &stubAdminCDKRepo{data: map[string]string{}}
	svc := service.NewCDKRedeemService(repo, stubAdminCDKEncryptor{}, &config.Config{JWT: config.JWTConfig{Secret: "adm-test"}}, nil).
		WithAllowInsecureLocalForTest()
	h := NewCDKRedeemHandler(svc)

	r := gin.New()
	g := r.Group("/api/v1/admin/cdk-redeem")
	g.GET("/config", h.GetConfig)
	g.PUT("/config", h.UpdateConfig)
	g.POST("/test", h.TestConnection)

	// GET default config
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/cdk-redeem/config", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"api_key_configured":false`)

	// PUT config
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/cdk-redeem/config", strings.NewReader(`{"enabled":true,"api_base_url":"`+srv.URL+`/api/v1","api_key":"cdk_live_12345678"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"api_key_masked":"cdk_****5678"`)
	require.NotContains(t, w.Body.String(), "cdk_live_12345678")

	// POST test with empty body uses stored config
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/admin/cdk-redeem/test", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"ok":true`)

	// POST test with bad key maps 401 -> 503
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/cdk-redeem/test", strings.NewReader(`{"api_base_url":"`+srv.URL+`/api/v1","api_key":"cdk_bad"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), "CDK_UPSTREAM_UNAVAILABLE")

	// PUT invalid JSON does not echo body
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/cdk-redeem/config", strings.NewReader(`{"api_key":"cdk_secret_leak`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.NotContains(t, w.Body.String(), "cdk_secret_leak")
}
