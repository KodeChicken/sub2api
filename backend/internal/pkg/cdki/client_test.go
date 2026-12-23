//go:build unit

package cdki

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	testAPIKey          = "cdk_test_secret_api_key_9988"
	testCode            = "SECRET-CDK-CODE-7766"
	testSessionSecret   = "eyJ-secret-session-token-5544"
	testClientSecret    = "pi_secret_client_secret_3322"
	testRedemptionToken = "rt_secret_redemption_token_1100"
	testPreflightToken  = "pt_secret_preflight_token_2211"
)

func TestValidateBaseURL_SSRFProtection(t *testing.T) {
	blocked := []string{
		"",
		"http://cdki.link/api/v1",
		"ftp://cdki.link/api/v1",
		"https://user:pass@cdki.link/api/v1",
		"https://cdki.link/api/v1?foo=bar",
		"https://cdki.link/api/v1#frag",
		"https://localhost/api/v1",
		"https://localhost.localdomain/api/v1",
		"https://sub.localhost/api/v1",
		"https://svc.internal/api/v1",
		"https://metadata.google.internal/computeMetadata/v1",
		"https://127.0.0.1/api/v1",
		"https://127.0.0.2:8443/api/v1",
		"https://10.0.0.1/api/v1",
		"https://172.16.0.1/api/v1",
		"https://192.168.1.1/api/v1",
		"https://169.254.169.254/latest/meta-data",
		"https://100.64.0.1/api/v1",
		"https://0.0.0.0/api/v1",
		"https://[::1]/api/v1",
		"https://[fc00::1]/api/v1",
		"https://[fe80::1]/api/v1",
		"https://[::ffff:127.0.0.1]/api/v1",
	}
	for _, raw := range blocked {
		_, err := ValidateBaseURL(raw, false)
		require.ErrorIs(t, err, ErrInvalidBaseURL, "expected blocked URL: %q", raw)
		_, err = NewClient(raw, testAPIKey)
		if raw == "" {
			// NewClient uses NormalizeBaseURL which falls back to DefaultBaseURL for empty strings.
			require.NoError(t, err)
			continue
		}
		require.ErrorIs(t, err, ErrInvalidBaseURL, "expected NewClient to block URL: %q", raw)
	}

	got, err := ValidateBaseURL("https://cdki.link/api/v1/", false)
	require.NoError(t, err)
	require.Equal(t, "https://cdki.link/api/v1", got)

	_, err = NewClient("https://cdki.link/api/v1", "   ")
	require.ErrorIs(t, err, ErrEmptyAPIKey)
}

func TestNormalizeSessionJSON(t *testing.T) {
	// Object input
	obj, err := NormalizeSessionJSON(json.RawMessage(`  { "accessToken": "tok" }  `))
	require.NoError(t, err)
	require.Equal(t, `{"accessToken":"tok"}`, string(obj))

	// JSON-encoded string input containing an object
	encoded, err := json.Marshal(`{"accessToken":"tok2"}`)
	require.NoError(t, err)
	obj, err = NormalizeSessionJSON(encoded)
	require.NoError(t, err)
	require.Equal(t, `{"accessToken":"tok2"}`, string(obj))

	for _, bad := range []string{``, `null`, `[]`, `"not-json"`, `123`, `"{bad"`} {
		_, err = NormalizeSessionJSON(json.RawMessage(bad))
		require.ErrorIs(t, err, ErrInvalidSession, "expected invalid session for %q", bad)
	}
}

func TestClient_AllEndpoints(t *testing.T) {
	type callRecord struct {
		method         string
		path           string
		auth           string
		idempotencyKey string
		body           string
	}
	var last callRecord

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		last = callRecord{
			method:         r.Method,
			path:           r.URL.Path,
			auth:           r.Header.Get("Authorization"),
			idempotencyKey: r.Header.Get("Idempotency-Key"),
			body:           string(b),
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/application":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"name":"Demo App","enabled":true,"scopes":["redeem:write"],"rpm":120,"ip_allowlist":["1.2.3.4"]},"request_id":"req_1"}`))
		case "POST /api/v1/redemptions/previews":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"redemption_token":"` + testRedemptionToken + `","credential_type":"cdk","product":"plus","plan":"monthly","plan_id":"p1","title":"Plus"}}`))
		case "POST /api/v1/redemptions/preflights":
			w.Header().Set("Retry-After", "7")
			_, _ = w.Write([]byte(`{"ok":true,"data":{"status":"pricing","preflight_token":"` + testPreflightToken + `","account_email":"a@example.com","billing_required":true,"quote":{"amount_minor":990}}}`))
		case "POST /api/v1/redemptions":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"queued","can_resubmit":false,"can_update_session":false,"required_action":{"type":"payment_verification","url":"https://cdki.link/pay/1"}}}`))
		case "GET /api/v1/redemptions/ord_1":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"order":{"id":"ord_1","status":"processing","can_update_session":true,"version":2}}}`))
		case "PUT /api/v1/redemptions/ord_1/account-session":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"processing","version":3}}`))
		case "POST /api/v1/redemptions/ord_1/cancellations":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"cancelling","version":4}}`))
		case "GET /api/v1/redemptions/ord_1/invoice":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"invoice":{"id":"inv_1","order_id":"ord_1","invoice_number":"INV-1","status":"paid","url":"https://cdki.link/inv/1","provider":"cdki"}}}`))
		case "POST /api/v1/redemptions/ord_1/verification-sessions":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"provider":"stripe","publishable_key":"pk_test_1","client_secret":"` + testClientSecret + `"}}`))
		case "GET /api/v1/redemptions/ord_1/verification-code":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"code":"123456"}}`))
		case "GET /api/v1/redemptions/ord_missing/verification-code":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"CODE_NOT_READY","message":"not yet"},"request_id":"req_404"}`))
		case "POST /api/v1/redemptions/ord_1/verification-results":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"ord_1","status":"completed"}}`))
		case "POST /api/v1/code-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"cdk_code":"CDK-1","status":"used","used":true,"order":{"id":"ord_1","status":"completed"}}}`))
		case "POST /api/v1/code-batch-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"total":2,"max":100,"results":[{"cdk_code":"CDK-1","status":"unused"},{"cdk_code":"CDK-2","status":"used","message":"raw cdki text"}]}}`))
		case "POST /api/v1/account-checks":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"account_email":"a@example.com","account_status":"active","current_plan":"free","plus_50_percent_discount":{"eligible":true,"percent_off":50,"reason":"ok"},"upgrade":{"eligible":true,"reason":"ok","plans":[{"id":"pro","label":"Pro","eligible":true,"reason":"ok","quote":{"amount":100}}]}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL+"/api/v1", testAPIKey, WithAllowInsecureLocalForTest())
	require.NoError(t, err)
	ctx := context.Background()
	sessionObj := json.RawMessage(`{"accessToken":"` + testSessionSecret + `"}`)

	// 1. GetApplication
	app, err := client.GetApplication(ctx)
	require.NoError(t, err)
	require.Equal(t, "Demo App", app.Name)
	require.Equal(t, "Bearer "+testAPIKey, last.auth)

	// 2. PreviewRedemption
	preview, err := client.PreviewRedemption(ctx, testCode)
	require.NoError(t, err)
	require.Equal(t, testRedemptionToken, preview.RedemptionToken)
	require.Equal(t, "POST", last.method)
	require.Equal(t, "/api/v1/redemptions/previews", last.path)

	// 3. PreflightRedemption (with JSON string session normalized into object + Retry-After header)
	sessionAsStr, err := json.Marshal(string(sessionObj))
	require.NoError(t, err)
	preflight, err := client.PreflightRedemption(ctx, testRedemptionToken, sessionAsStr)
	require.NoError(t, err)
	require.Equal(t, "pricing", preflight.Status)
	require.Equal(t, 7, preflight.RetryAfter)
	require.Contains(t, last.body, `"session":{"accessToken":`)

	// 4. SubmitRedemption (202) - exact upstream schema with no extra fields
	order, err := client.SubmitRedemption(ctx, "idem-key-1234", SubmitRedemptionRequest{
		PreflightToken:  testPreflightToken,
		ClientRequestID: "client-req-1",
		BillingName:     "Jane Doe",
		BillingAddress:  &BillingAddress{Line1: "123 Main St", City: "Wilmington", State: "DE", PostalCode: "19801", Country: "US"},
	})
	require.NoError(t, err)
	require.Equal(t, "ord_1", order.ID)
	require.Equal(t, "idem-key-1234", last.idempotencyKey)
	var submitBody map[string]any
	require.NoError(t, json.Unmarshal([]byte(last.body), &submitBody))
	allowedSubmitKeys := map[string]bool{
		"preflight_token":   true,
		"client_request_id": true,
		"billing_name":      true,
		"billing_address":   true,
	}
	for k := range submitBody {
		require.True(t, allowedSubmitKeys[k], "unexpected field %q in POST /redemptions body: %s", k, last.body)
	}
	require.Equal(t, testPreflightToken, submitBody["preflight_token"])
	require.Equal(t, "client-req-1", submitBody["client_request_id"])
	require.NotContains(t, submitBody, "redemption_token")
	require.NotContains(t, submitBody, "session")
	require.NotContains(t, submitBody, "plan_id")

	// Missing required fields rejected before hitting upstream
	_, err = client.SubmitRedemption(ctx, "idem-key-1234", SubmitRedemptionRequest{ClientRequestID: "client-req-1"})
	apiErr, ok := AsAPIError(err)
	require.True(t, ok)
	require.Equal(t, "INVALID_PREFLIGHT_TOKEN", apiErr.Code)

	_, err = client.SubmitRedemption(ctx, "idem-key-1234", SubmitRedemptionRequest{PreflightToken: testPreflightToken})
	apiErr, ok = AsAPIError(err)
	require.True(t, ok)
	require.Equal(t, "INVALID_CLIENT_REQUEST_ID", apiErr.Code)

	// 5. GetRedemption (nested order envelope)
	order, err = client.GetRedemption(ctx, "ord_1")
	require.NoError(t, err)
	require.True(t, order.CanUpdateSession)
	require.Equal(t, int64(2), order.Version)

	// 6. RefreshAccountSession
	order, err = client.RefreshAccountSession(ctx, "ord_1", "idem-key-2345", sessionObj)
	require.NoError(t, err)
	require.Equal(t, int64(3), order.Version)
	require.Equal(t, "PUT", last.method)
	require.Equal(t, "idem-key-2345", last.idempotencyKey)

	// 7. CancelRedemption (202)
	order, err = client.CancelRedemption(ctx, "ord_1", "idem-key-3456")
	require.NoError(t, err)
	require.Equal(t, "cancelling", order.Status)
	require.Equal(t, "idem-key-3456", last.idempotencyKey)

	// 8. GetInvoice
	inv, err := client.GetInvoice(ctx, "ord_1")
	require.NoError(t, err)
	require.Equal(t, "INV-1", inv.InvoiceNumber)

	// 9. CreateVerificationSession
	vs, err := client.CreateVerificationSession(ctx, "ord_1")
	require.NoError(t, err)
	require.Equal(t, testClientSecret, vs.ClientSecret)

	// 10. GetVerificationCode (found & 404)
	vc, found, err := client.GetVerificationCode(ctx, "ord_1")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "123456", vc.Code)

	vc, found, err = client.GetVerificationCode(ctx, "ord_missing")
	require.NoError(t, err)
	require.False(t, found)
	require.Nil(t, vc)

	// 11. SubmitVerificationResult
	order, err = client.SubmitVerificationResult(ctx, "ord_1")
	require.NoError(t, err)
	require.Equal(t, "completed", order.Status)

	// 12. QueryCode
	lookup, err := client.QueryCode(ctx, testCode)
	require.NoError(t, err)
	require.True(t, lookup.Used)
	require.NotNil(t, lookup.Order)

	// 13. BatchQueryCodes (valid & out-of-range)
	batch, err := client.BatchQueryCodes(ctx, []string{"CDK-1", "CDK-2"})
	require.NoError(t, err)
	require.Equal(t, 2, batch.Total)
	_, err = client.BatchQueryCodes(ctx, nil)
	require.ErrorIs(t, err, ErrInvalidBatchSize)
	tooMany := make([]string, MaxBatchQueryCodes+1)
	for i := range tooMany {
		tooMany[i] = "CDK"
	}
	_, err = client.BatchQueryCodes(ctx, tooMany)
	require.ErrorIs(t, err, ErrInvalidBatchSize)

	// 14. CheckAccount
	check, err := client.CheckAccount(ctx, sessionObj)
	require.NoError(t, err)
	require.Equal(t, "a@example.com", check.AccountEmail)
	require.True(t, check.Plus50PercentDiscount.Eligible)
}

func TestClient_UpstreamOpenAPIAlignment(t *testing.T) {
	previewMode := "string"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/redemptions/previews":
			if previewMode == "string" {
				_, _ = w.Write([]byte(`{"ok":true,"data":{"redemption_token":"rt_s","credential_type":"cdk","raw_summary":"Standard plan"}}`))
			} else {
				_, _ = w.Write([]byte(`{"ok":true,"data":{"redemption_token":"rt_o","credential_type":"cdk","raw_summary":{"note":"Standard","quote":99}}}`))
			}
		case "POST /api/v1/code-queries":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"cdk_code":"CDK-FLAT","status":"completed","used":true,"id":"ord_flat","client_request_id":"req_c1","can_resubmit":false,"can_update_session":true,"account_email":"u@example.com","product":"plus","plan":"Plus","plan_id":"plus","result":{"error_code":"ACCOUNT_COOLDOWN","message":"raw"},"version":5}}`))
		case "POST /api/v1/account-checks":
			_, _ = w.Write([]byte(`{"ok":true,"data":{"account_email":"u@example.com","account_status":"active","current_plan":"free","subscription":{"offers":{"plus_50_percent_discount":{"eligible":null,"percent_off":50,"reason":"temporarily_unknown"}},"upgrade":{"eligible":true,"reason":"ok","plans":[{"id":"pro","label":"Pro","eligible":true,"reason":"ok","quote":{"amount_minor":20000}}]}}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL+"/api/v1", testAPIKey, WithAllowInsecureLocalForTest())
	require.NoError(t, err)
	ctx := context.Background()

	// PreviewRedemption accepts both string and object raw_summary without unmarshal error
	previewStr, err := client.PreviewRedemption(ctx, testCode)
	require.NoError(t, err)
	require.Equal(t, `"Standard plan"`, string(previewStr.RawSummary))

	previewMode = "object"
	previewObj, err := client.PreviewRedemption(ctx, testCode)
	require.NoError(t, err)
	require.JSONEq(t, `{"note":"Standard","quote":99}`, string(previewObj.RawSummary))

	// QueryCode maps flat owned-order fields onto lookup.Order
	lookup, err := client.QueryCode(ctx, testCode)
	require.NoError(t, err)
	require.NotNil(t, lookup.Order)
	require.Equal(t, "ord_flat", lookup.Order.ID)
	require.Equal(t, "completed", lookup.Order.Status)
	require.Equal(t, "req_c1", lookup.Order.ClientRequestID)
	require.True(t, lookup.Order.CanUpdateSession)
	require.Equal(t, int64(5), lookup.Order.Version)
	require.NotNil(t, lookup.Order.Result)
	require.Equal(t, "ACCOUNT_COOLDOWN", lookup.Order.Result.ErrorCode)

	// CheckAccount flattens nested subscription.offers.plus_50_percent_discount & subscription.upgrade (eligible: null safe)
	check, err := client.CheckAccount(ctx, json.RawMessage(`{"accessToken":"tok"}`))
	require.NoError(t, err)
	require.False(t, check.Plus50PercentDiscount.Eligible)
	require.Equal(t, 50, check.Plus50PercentDiscount.PercentOff)
	require.Equal(t, "temporarily_unknown", check.Plus50PercentDiscount.Reason)
	require.True(t, check.Upgrade.Eligible)
	require.Len(t, check.Upgrade.Plans, 1)
	require.Equal(t, "pro", check.Upgrade.Plans[0].ID)
}

func TestClient_ErrorResponsesAndSecretRedaction(t *testing.T) {
	cases := []struct {
		name           string
		status         int
		retryAfter     string
		body           string
		wantCode       string
		wantRetryAfter int
		wantUncertain  bool
	}{
		{
			name:   "401 unauthorized",
			status: http.StatusUnauthorized,
			body:   `{"ok":false,"error":{"code":"UNAUTHORIZED","message":"bad key ` + testAPIKey + `"},"request_id":"req_secret"}`,
			wantCode: "UNAUTHORIZED",
		},
		{
			name:   "403 ip not allowed",
			status: http.StatusForbidden,
			body:   `{"ok":false,"error":{"code":"IP_NOT_ALLOWED","message":"denied for ` + testCode + `"}}`,
			wantCode: "IP_NOT_ALLOWED",
		},
		{
			name:   "404 not found",
			status: http.StatusNotFound,
			body:   `{"ok":false,"error":{"code":"CODE_NOT_FOUND","message":"missing"}}`,
			wantCode: "CODE_NOT_FOUND",
		},
		{
			name:   "409 conflict",
			status: http.StatusConflict,
			body:   `{"ok":false,"error":{"code":"CDK_LOCKED","message":"locked"}}`,
			wantCode: "CDK_LOCKED",
		},
		{
			name:           "422 retry after",
			status:         http.StatusUnprocessableEntity,
			retryAfter:     "12",
			body:           `{"ok":false,"error":{"code":"ACCOUNT_COOLDOWN","message":"wait ` + testSessionSecret + `"}}`,
			wantCode:       "ACCOUNT_COOLDOWN",
			wantRetryAfter: 12,
		},
		{
			name:           "429 rate limited",
			status:         http.StatusTooManyRequests,
			retryAfter:     "30",
			body:           `{"ok":false,"error":{"code":"RATE_LIMITED","message":"slow down ` + testClientSecret + `"}}`,
			wantCode:       "RATE_LIMITED",
			wantRetryAfter: 30,
		},
		{
			name:          "503 uncertain outcome",
			status:        http.StatusServiceUnavailable,
			body:          `{"ok":false,"error":{"code":"OUTCOME_UNKNOWN","message":"unknown ` + testRedemptionToken + ` ` + testPreflightToken + `","uncertain":true}}`,
			wantCode:      "OUTCOME_UNKNOWN",
			wantUncertain: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client, err := NewClient(srv.URL+"/api/v1", testAPIKey, WithAllowInsecureLocalForTest())
			require.NoError(t, err)

			_, err = client.PreviewRedemption(context.Background(), testCode)
			require.Error(t, err)
			apiErr, ok := AsAPIError(err)
			require.True(t, ok)
			require.Equal(t, tc.status, apiErr.StatusCode)
			require.Equal(t, tc.wantCode, apiErr.Code)
			require.Equal(t, tc.wantRetryAfter, apiErr.RetryAfter)
			require.Equal(t, tc.wantUncertain, apiErr.Uncertain)

			errStr := err.Error()
			for _, secret := range []string{testAPIKey, testCode, testSessionSecret, testClientSecret, testRedemptionToken, testPreflightToken, "req_secret"} {
				require.False(t, strings.Contains(errStr, secret), "error string leaked secret %q: %s", secret, errStr)
			}
		})
	}
}
