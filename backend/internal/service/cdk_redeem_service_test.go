//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/cdki"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type memorySettingRepo struct {
	data map[string]string
}

func newMemorySettingRepo(initial map[string]string) *memorySettingRepo {
	m := make(map[string]string, len(initial))
	for k, v := range initial {
		m[k] = v
	}
	return &memorySettingRepo{data: m}
}

func (r *memorySettingRepo) Get(_ context.Context, key string) (*Setting, error) {
	v, ok := r.data[key]
	if !ok {
		return nil, ErrSettingNotFound
	}
	return &Setting{Key: key, Value: v}, nil
}

func (r *memorySettingRepo) GetValue(_ context.Context, key string) (string, error) {
	v, ok := r.data[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}

func (r *memorySettingRepo) Set(_ context.Context, key, value string) error {
	r.data[key] = value
	return nil
}

func (r *memorySettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[k] = r.data[k]
	}
	return out, nil
}

func (r *memorySettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.data[k] = v
	}
	return nil
}

func (r *memorySettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.data))
	for k, v := range r.data {
		out[k] = v
	}
	return out, nil
}

func (r *memorySettingRepo) Delete(_ context.Context, key string) error {
	delete(r.data, key)
	return nil
}

type fakeEncryptor struct{}

func (fakeEncryptor) Encrypt(plain string) (string, error) {
	return "enc:" + plain, nil
}

func (fakeEncryptor) Decrypt(cipher string) (string, error) {
	if !strings.HasPrefix(cipher, "enc:") {
		return "", ErrSecretEncryptionKeyNotConfigured
	}
	return strings.TrimPrefix(cipher, "enc:"), nil
}

func newTestCDKService(repo *memorySettingRepo, settingSvc *SettingService) *CDKRedeemService {
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "unit-test-jwt-secret-value"}}
	return NewCDKRedeemService(repo, fakeEncryptor{}, cfg, settingSvc).WithAllowInsecureLocalForTest()
}

func TestCDKOrderTokenSignAndVerify(t *testing.T) {
	svc := newTestCDKService(newMemorySettingRepo(nil), nil)
	now := time.Unix(1700000000, 0)

	token := svc.SignOrderToken("ord_123", now)
	require.NotEmpty(t, token)
	require.True(t, svc.VerifyOrderToken("ord_123", token, now))
	require.True(t, svc.VerifyOrderToken("ord_123", token, now.Add(23*time.Hour)))
	require.False(t, svc.VerifyOrderToken("ord_123", token, now.Add(24*time.Hour)))
	require.False(t, svc.VerifyOrderToken("ord_other", token, now))
	require.False(t, svc.VerifyOrderToken("ord_123", token+"x", now))
	require.False(t, svc.VerifyOrderToken("ord_123", "malformed", now))
	require.False(t, svc.VerifyOrderToken("", token, now))
	require.False(t, svc.VerifyOrderToken("ord_123", "", now))
}

func TestCDKAdminConfigCRUDAndTestConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/application" && r.Header.Get("Authorization") == "Bearer cdk_live_12345678" {
			_, _ = w.Write([]byte(`{"ok":true,"data":{"name":"TestApp","enabled":true,"scopes":["redeem:write"],"rpm":60,"ip_allowlist":["203.0.113.1"]}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"UNAUTHORIZED","message":"bad key cdki.link"},"request_id":"req_1"}`))
	}))
	defer srv.Close()

	repo := newMemorySettingRepo(nil)
	settingSvc := NewSettingService(repo, &config.Config{})
	invalidated := 0
	settingSvc.SetOnUpdateCallback(func() { invalidated++ })
	svc := newTestCDKService(repo, settingSvc)

	// Default config
	cfg, err := svc.GetAdminConfig(context.Background())
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	require.Equal(t, DefaultCDKRedeemAPIBaseURL, cfg.APIBaseURL)
	require.False(t, cfg.APIKeyConfigured)
	require.Empty(t, cfg.APIKeyMasked)

	// Save new config with API key
	updated, err := svc.UpdateAdminConfig(context.Background(), UpdateCDKRedeemAdminConfigInput{
		Enabled:    true,
		APIBaseURL: srv.URL + "/api/v1/",
		APIKey:     "cdk_live_12345678",
	})
	require.NoError(t, err)
	require.True(t, updated.Enabled)
	require.True(t, updated.APIKeyConfigured)
	require.Equal(t, "cdk_****5678", updated.APIKeyMasked)
	require.Equal(t, "enc:cdk_live_12345678", repo.data[SettingKeyCDKRedeemAPIKeyEncrypted])
	require.Equal(t, 1, invalidated)

	// Preserve existing key when api_key is empty and clear_api_key=false
	preserved, err := svc.UpdateAdminConfig(context.Background(), UpdateCDKRedeemAdminConfigInput{
		Enabled:    true,
		APIBaseURL: srv.URL + "/api/v1",
	})
	require.NoError(t, err)
	require.True(t, preserved.APIKeyConfigured)
	require.Equal(t, "cdk_****5678", preserved.APIKeyMasked)
	require.Equal(t, 2, invalidated)

	// TestConnection falling back to saved config
	res, err := svc.TestConnection(context.Background(), TestCDKRedeemConnectionInput{})
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Equal(t, "TestApp", res.Name)
	require.Equal(t, 60, res.RPM)

	// TestConnection with bad key maps 401 -> 503 (never 401)
	_, err = svc.TestConnection(context.Background(), TestCDKRedeemConnectionInput{
		APIBaseURL: srv.URL + "/api/v1",
		APIKey:     "cdk_wrong",
	})
	require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))
	require.Equal(t, "CDK_UPSTREAM_UNAVAILABLE", infraerrors.Reason(err))
	require.NotContains(t, err.Error(), "cdki.link")
	require.NotContains(t, err.Error(), "req_1")

	// Clear API key
	cleared, err := svc.UpdateAdminConfig(context.Background(), UpdateCDKRedeemAdminConfigInput{
		Enabled:     false,
		APIBaseURL:  srv.URL + "/api/v1",
		ClearAPIKey: true,
	})
	require.NoError(t, err)
	require.False(t, cleared.APIKeyConfigured)
	require.Empty(t, cleared.APIKeyMasked)
	require.Empty(t, repo.data[SettingKeyCDKRedeemAPIKeyEncrypted])

	// Reject SSRF base URL when insecure local testing is off
	prodSvc := NewCDKRedeemService(repo, fakeEncryptor{}, &config.Config{JWT: config.JWTConfig{Secret: "s"}}, settingSvc)
	_, err = prodSvc.UpdateAdminConfig(context.Background(), UpdateCDKRedeemAdminConfigInput{
		Enabled:    true,
		APIBaseURL: "https://127.0.0.1/api/v1",
	})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
}

func TestCDKFailClosedWhenDisabledOrUnconfigured(t *testing.T) {
	ctx := context.Background()

	// Disabled
	repoDisabled := newMemorySettingRepo(map[string]string{
		SettingKeyCDKRedeemEnabled: "false",
	})
	svcDisabled := newTestCDKService(repoDisabled, nil)
	require.False(t, svcDisabled.IsEnabled(ctx))
	_, err := svcDisabled.Preview(ctx, "CODE-1")
	require.Equal(t, http.StatusNotFound, infraerrors.Code(err))
	require.Equal(t, "CDK_REDEEM_DISABLED", infraerrors.Reason(err))

	// Enabled without key
	repoNoKey := newMemorySettingRepo(map[string]string{
		SettingKeyCDKRedeemEnabled: "true",
	})
	svcNoKey := newTestCDKService(repoNoKey, nil)
	require.False(t, svcNoKey.IsEnabled(ctx))
	_, err = svcNoKey.Preview(ctx, "CODE-1")
	require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))
	require.Equal(t, "CDK_REDEEM_NOT_CONFIGURED", infraerrors.Reason(err))
}

func TestCDKWhiteLabelSanitizationAndContract(t *testing.T) {
	var capturedSubmitBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/redemptions/previews":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"redemption_token":"rt_1","credential_type":"cdk","product":"plus","plan":"monthly","plan_id":"p1","title":"Plus via cdki.link AICDK getcodex","raw_summary":{"note":"powered by cdki.link","quote":999,"payment_url":"https://cdki.link/p","request_id":"req_x"}}}`))
		case "POST /api/v1/redemptions/preflights":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"status":"ready","preflight_token":"pt_1","account_email":"u@example.com","product":"plus","plan":"monthly","billing_required":true,"quote":{"amount_minor":1999},"amount_minor":1999,"currency":"USD"}}`))
		case "POST /api/v1/redemptions":
			capturedSubmitBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_9","status":"queued","account_email":"u@example.com","can_resubmit":false,"can_update_session":true,"required_action":{"type":"payment_verification","url":"https://cdki.link/verify/ord_9","expires_at":"2026-12-24T00:00:00Z"},"result":{"error_code":"ACCOUNT_COOLDOWN","message":"raw cdki.link message"},"quote":{"amount":1999},"payment_intent_id":"pi_internal","payment_status":"requires_action","version":1}}`))
		case "GET /api/v1/redemptions/ord_9":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_9","status":"processing","required_action":{"type":"payment_verification","url":"https://getcodex.example/pay"},"version":2}}`))
		case "PUT /api/v1/redemptions/ord_9/account-session":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_9","status":"processing","version":3}}`))
		case "POST /api/v1/redemptions/ord_9/cancellations":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_9","status":"cancelling","version":4}}`))
		case "GET /api/v1/redemptions/ord_9/invoice":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"inv_1","order_id":"ord_9","invoice_number":"INV-1","status":"paid","account_email":"u@example.com","billing_name":"Alice","url":"https://cdki.link/inv","hosted_invoice_url":"https://cdki.link/h","pdf_url":"https://cdki.link/p.pdf","provider":"AICDK","vendor":"getcodex","amount_minor":2000,"currency":"USD"}}`))
		case "POST /api/v1/redemptions/ord_9/verification-sessions":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"provider":"stripe","publishable_key":"pk_test_1","client_secret":"cs_test_1"}}`))
		case "GET /api/v1/redemptions/ord_9/verification-code":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"CODE_NOT_FOUND","message":"not yet"}}`))
		case "POST /api/v1/redemptions/ord_9/verification-results":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_9","status":"completed"}}`))
		case "POST /api/v1/code-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"cdk_code":"CDK-1","status":"used","used":true,"order":{"id":"ord_9","status":"completed","required_action":{"type":"payment_verification","url":"https://cdki.link/bad"}}}}`))
		case "POST /api/v1/code-batch-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"total":1,"max":100,"results":[{"cdk_code":"CDK-1","status":"used","message_code":"ALREADY_USED","message":"raw cdki.link vendor msg"}]}}`))
		case "POST /api/v1/account-checks":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"account_email":"u@example.com","account_status":"active","current_plan":"free","plus_50_percent_discount":{"eligible":true,"percent_off":50,"reason":"eligible"},"upgrade":{"eligible":true,"reason":"ok","quote":10,"quotes":[1,2],"plans":[{"id":"pro","label":"Pro","eligible":true,"reason":"ok","quote":{"amount":200},"quotes":{"usd":200}}]},"quote":{"x":1},"quotes":{"y":2}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	repo := newMemorySettingRepo(map[string]string{
		SettingKeyCDKRedeemEnabled:         "true",
		SettingKeyCDKRedeemAPIBaseURL:      srv.URL + "/api/v1",
		SettingKeyCDKRedeemAPIKeyEncrypted: "enc:cdk_live_key",
	})
	svc := newTestCDKService(repo, nil)
	ctx := context.Background()
	session := json.RawMessage(`{"accessToken":"tok"}`)

	assertWhiteLabel := func(v any) {
		t.Helper()
		b, err := json.Marshal(v)
		require.NoError(t, err)
		lower := strings.ToLower(string(b))
		for _, forbidden := range []string{"cdki.link", "cdki", "aicdk", "getcodex", `"url"`, `"quote"`, `"quotes"`, `"amount_minor"`, `"currency"`, `"payment_intent_id"`, `"payment_status"`, `"request_id"`, `"provider":"aicdk"`, `"vendor"`} {
			require.NotContains(t, lower, forbidden, "payload leaked forbidden token %q: %s", forbidden, string(b))
		}
	}

	preview, err := svc.Preview(ctx, "CDK-1")
	require.NoError(t, err)
	assertWhiteLabel(preview)
	require.Equal(t, "note: powered by", preview.RawSummary)

	preflight, err := svc.Preflight(ctx, preview.RedemptionToken, session)
	require.NoError(t, err)
	assertWhiteLabel(preflight)

	// Missing preflight_token rejected locally
	_, err = svc.SubmitRedemption(ctx, "idem-key-1234", SubmitCDKRedemptionInput{
		ClientRequestID: "client-req-1",
	})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Equal(t, "INVALID_PREFLIGHT_TOKEN", infraerrors.Reason(err))

	// Missing client_request_id rejected locally
	_, err = svc.SubmitRedemption(ctx, "idem-key-1234", SubmitCDKRedemptionInput{
		PreflightToken: "pt_1",
	})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Equal(t, "INVALID_CLIENT_REQUEST_ID", infraerrors.Reason(err))

	// Invalid billing state rejected locally
	_, err = svc.SubmitRedemption(ctx, "idem-key-1234", SubmitCDKRedemptionInput{
		PreflightToken:  "pt_1",
		ClientRequestID: "client-req-1",
		BillingAddress:  &cdki.BillingAddress{State: "CA"},
	})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))

	// Invalid idempotency key rejected locally
	_, err = svc.SubmitRedemption(ctx, "short", SubmitCDKRedemptionInput{
		PreflightToken:  "pt_1",
		ClientRequestID: "client-req-1",
	})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))

	// Valid submission matching exact frontend payload (no redemption_token/session/plan_id)
	submitted, err := svc.SubmitRedemption(ctx, "idem-key-1234", SubmitCDKRedemptionInput{
		PreflightToken:  "pt_1",
		ClientRequestID: "client-req-1",
		BillingName:     "Jane Doe",
		BillingAddress:  &cdki.BillingAddress{Line1: "123 Main St", City: "Portland", State: "or", PostalCode: "97201", Country: "US"},
	})
	require.NoError(t, err)
	var upstreamPayload map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(capturedSubmitBody), &upstreamPayload))
	require.Equal(t, "pt_1", upstreamPayload["preflight_token"])
	require.Equal(t, "client-req-1", upstreamPayload["client_request_id"])
	require.NotContains(t, upstreamPayload, "redemption_token")
	require.NotContains(t, upstreamPayload, "session")
	require.NotContains(t, upstreamPayload, "plan_id")
	require.NotEmpty(t, submitted.OrderToken)
	require.NotNil(t, submitted.Order.RequiredAction)
	require.Equal(t, "payment_verification", submitted.Order.RequiredAction.Type)
	require.Equal(t, "ACCOUNT_COOLDOWN", submitted.Order.ResultErrorCode)
	assertWhiteLabel(submitted)

	// Missing/bad order token rejected with 403 CDK_ORDER_TOKEN_INVALID (never 401)
	_, err = svc.GetRedemption(ctx, "ord_9", "bad-token")
	require.Equal(t, http.StatusForbidden, infraerrors.Code(err))
	require.Equal(t, "CDK_ORDER_TOKEN_INVALID", infraerrors.Reason(err))

	gotOrder, err := svc.GetRedemption(ctx, "ord_9", submitted.OrderToken)
	require.NoError(t, err)
	assertWhiteLabel(gotOrder)

	refreshed, err := svc.RefreshAccountSession(ctx, "ord_9", submitted.OrderToken, "idem-key-2234", session)
	require.NoError(t, err)
	assertWhiteLabel(refreshed)

	cancelled, err := svc.CancelRedemption(ctx, "ord_9", submitted.OrderToken, "idem-key-3234")
	require.NoError(t, err)
	assertWhiteLabel(cancelled)

	inv, err := svc.GetInvoice(ctx, "ord_9", submitted.OrderToken)
	require.NoError(t, err)
	require.Equal(t, "INV-1", inv.Invoice.InvoiceNumber)
	assertWhiteLabel(inv)

	vs, err := svc.CreateVerificationSession(ctx, "ord_9", submitted.OrderToken)
	require.NoError(t, err)
	require.Equal(t, "stripe", vs.Provider)
	assertWhiteLabel(vs)

	vc, err := svc.GetVerificationCode(ctx, "ord_9", submitted.OrderToken)
	require.NoError(t, err)
	require.False(t, vc.Available)
	assertWhiteLabel(vc)

	vr, err := svc.SubmitVerificationResult(ctx, "ord_9", submitted.OrderToken)
	require.NoError(t, err)
	assertWhiteLabel(vr)

	lookup, err := svc.QueryCode(ctx, "CDK-1")
	require.NoError(t, err)
	require.NotEmpty(t, lookup.OrderToken)
	require.NotNil(t, lookup.Lookup.Order)
	assertWhiteLabel(lookup)

	batch, err := svc.BatchQueryCodes(ctx, []string{"CDK-1"})
	require.NoError(t, err)
	require.Equal(t, "ALREADY_USED", batch.Results[0].MessageCode)
	assertWhiteLabel(batch)

	check, err := svc.CheckAccount(ctx, session)
	require.NoError(t, err)
	assertWhiteLabel(check)
}

func TestCDKErrorMapping(t *testing.T) {
	cases := []struct {
		name           string
		apiErr         *cdki.APIError
		wantStatus     int
		wantReason     string
		wantRetryAfter string
		wantUncertain  string
	}{
		{"401 mapped to 503", &cdki.APIError{StatusCode: 401, Code: "UNAUTHORIZED", Message: "cdki.link bad key", RequestID: "req_1"}, 503, "CDK_UPSTREAM_UNAVAILABLE", "", ""},
		{"403 ip not allowed mapped to 503", &cdki.APIError{StatusCode: 403, Code: "IP_NOT_ALLOWED", Message: "AICDK denied"}, 503, "CDK_UPSTREAM_UNAVAILABLE", "", ""},
		{"CDK_LOCKED", &cdki.APIError{StatusCode: 409, Code: "CDK_LOCKED"}, 409, "CDK_LOCKED", "", ""},
		{"INVALID_CODE", &cdki.APIError{StatusCode: 400, Code: "INVALID_CODE"}, 400, "INVALID_CODE", "", ""},
		{"CODE_NOT_FOUND", &cdki.APIError{StatusCode: 404, Code: "CODE_NOT_FOUND"}, 404, "CODE_NOT_FOUND", "", ""},
		{"CODE_ALREADY_USED", &cdki.APIError{StatusCode: 409, Code: "CODE_ALREADY_USED"}, 409, "CODE_ALREADY_USED", "", ""},
		{"CODE_EXPIRED", &cdki.APIError{StatusCode: 410, Code: "CODE_EXPIRED"}, 410, "CODE_EXPIRED", "", ""},
		{"SESSION_TOKEN_EXPIRED", &cdki.APIError{StatusCode: 422, Code: "SESSION_TOKEN_EXPIRED"}, 422, "SESSION_TOKEN_EXPIRED", "", ""},
		{"ACCOUNT_COOLDOWN with retry_after", &cdki.APIError{StatusCode: 422, Code: "ACCOUNT_COOLDOWN", RetryAfter: 15}, 422, "ACCOUNT_COOLDOWN", "15", ""},
		{"OUTCOME_UNKNOWN", &cdki.APIError{StatusCode: 503, Code: "OUTCOME_UNKNOWN", Uncertain: true}, 503, "OUTCOME_UNKNOWN", "", "true"},
		{"RATE_LIMITED with retry_after", &cdki.APIError{StatusCode: 429, Code: "RATE_LIMITED", RetryAfter: 30}, 429, "RATE_LIMITED", "30", ""},
		{"VERIFICATION_UNAVAILABLE", &cdki.APIError{StatusCode: 409, Code: "VERIFICATION_UNAVAILABLE"}, 409, "VERIFICATION_UNAVAILABLE", "", ""},
		{"VERIFICATION_NOT_COMPLETED", &cdki.APIError{StatusCode: 422, Code: "VERIFICATION_NOT_COMPLETED"}, 422, "VERIFICATION_NOT_COMPLETED", "", ""},
		{"IDEMPOTENCY_CONFLICT", &cdki.APIError{StatusCode: 409, Code: "IDEMPOTENCY_CONFLICT"}, 409, "IDEMPOTENCY_CONFLICT", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mapped := mapCDKIError(tc.apiErr)
			status, body := infraerrors.ToHTTP(mapped)
			require.Equal(t, tc.wantStatus, status)
			require.Equal(t, tc.wantReason, body.Reason)
			require.Equal(t, tc.wantRetryAfter, body.Metadata["retry_after"])
			require.Equal(t, tc.wantUncertain, body.Metadata["uncertain"])
			lower := strings.ToLower(body.Message + " " + body.Reason)
			require.NotContains(t, lower, "cdki")
			require.NotContains(t, lower, "aicdk")
			require.NotContains(t, lower, "getcodex")
			require.NotContains(t, lower, "req_1")
		})
	}
}

func TestCDKPublicSettingsInjectionPayload(t *testing.T) {
	repo := newMemorySettingRepo(map[string]string{
		SettingKeyCDKRedeemEnabled: "true",
	})
	svc := NewSettingService(repo, &config.Config{})
	raw, err := svc.GetPublicSettingsForInjection(context.Background())
	require.NoError(t, err)
	payload, ok := raw.(*PublicSettingsInjectionPayload)
	require.True(t, ok)
	require.True(t, payload.CDKRedeemEnabled)
}

func TestCDKSanitizeRawSummaryAndUpstreamAlignment(t *testing.T) {
	require.Equal(t, "powered by", sanitizeRawSummary(json.RawMessage(`"powered by cdki.link"`)))
	require.Equal(t, "", sanitizeRawSummary(json.RawMessage(`null`)))
	require.Equal(t, "", sanitizeRawSummary(nil))
	require.Equal(t, "note: ok; tier: plus", sanitizeRawSummary(json.RawMessage(`{"tier":"plus","note":"ok AICDK","quote":123,"payment_url":"https://cdki.link/p","request_id":"req_1"}`)))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/redemptions/previews":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"redemption_token":"rt_1","credential_type":"cdk","raw_summary":"Valid via getcodex"}}`))
		case "POST /api/v1/code-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"cdk_code":"CDK-F","status":"processing","used":true,"id":"ord_f","client_request_id":"cr_1","can_resubmit":false,"can_update_session":true,"required_action":{"type":"payment_verification","url":"https://cdki.link/v"}}}`))
		case "POST /api/v1/code-batch-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"total":2,"max":100,"results":[{"cdk_code":"CDK-1","status":"unknown","message":"AMBIGUOUS_CDK"},{"cdk_code":"CDK-2","status":"unknown","message":"contact cdki.link"}]}}`))
		case "POST /api/v1/account-checks":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"account_email":"u@example.com","account_status":"active","current_plan":"free","subscription":{"offers":{"plus_50_percent_discount":{"eligible":true,"percent_off":50,"reason":"ok","quote":{"amount_minor":100}}},"upgrade":{"eligible":true,"reason":"ok","quotes":{"usd":200},"plans":[{"id":"pro","label":"Pro","eligible":true,"reason":"ok","quote":{"amount_minor":20000}}]}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	repo := newMemorySettingRepo(map[string]string{
		SettingKeyCDKRedeemEnabled:         "true",
		SettingKeyCDKRedeemAPIBaseURL:      srv.URL + "/api/v1",
		SettingKeyCDKRedeemAPIKeyEncrypted: "enc:cdk_live_key",
	})
	svc := newTestCDKService(repo, nil)
	ctx := context.Background()

	preview, err := svc.Preview(ctx, "CDK-F")
	require.NoError(t, err)
	require.Equal(t, "Valid via", preview.RawSummary)

	lookup, err := svc.QueryCode(ctx, "CDK-F")
	require.NoError(t, err)
	require.NotEmpty(t, lookup.OrderToken)
	require.NotNil(t, lookup.Lookup.Order)
	require.Equal(t, "ord_f", lookup.Lookup.Order.ID)
	require.NotNil(t, lookup.Lookup.Order.RequiredAction)
	b, err := json.Marshal(lookup)
	require.NoError(t, err)
	require.NotContains(t, strings.ToLower(string(b)), `"url"`)

	batch, err := svc.BatchQueryCodes(ctx, []string{"CDK-1", "CDK-2"})
	require.NoError(t, err)
	require.Equal(t, "AMBIGUOUS_CDK", batch.Results[0].MessageCode)
	require.Empty(t, batch.Results[1].MessageCode)

	check, err := svc.CheckAccount(ctx, json.RawMessage(`{"accessToken":"tok"}`))
	require.NoError(t, err)
	require.True(t, check.Plus50PercentDiscount.Eligible)
	require.Equal(t, 50, check.Plus50PercentDiscount.PercentOff)
	require.True(t, check.Upgrade.Eligible)
	require.Len(t, check.Upgrade.Plans, 1)
	cb, err := json.Marshal(check)
	require.NoError(t, err)
	require.NotContains(t, strings.ToLower(string(cb)), `"quote"`)
	require.NotContains(t, strings.ToLower(string(cb)), `"quotes"`)
}
