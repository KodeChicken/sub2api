//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func makeTestJWT(t *testing.T, alg string, claims map[string]any) string {
	t.Helper()
	hdrBytes, err := json.Marshal(map[string]any{"alg": alg, "typ": "JWT"})
	require.NoError(t, err)
	payBytes, err := json.Marshal(claims)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(hdrBytes) + "." +
		base64.RawURLEncoding.EncodeToString(payBytes) + ".sig"
}

func TestCDKAccountInvoice_ListAndDownloadPDF(t *testing.T) {
	now := time.Unix(1798500000, 0)
	validJWT := makeTestJWT(t, "RS256", map[string]any{
		"exp": now.Add(time.Hour).Unix(),
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acc-uuid-1",
		},
		"https://api.openai.com/profile": map[string]any{
			"email": "buyer@example.com",
		},
	})
	expiredJWT := makeTestJWT(t, "RS256", map[string]any{
		"exp": now.Add(-time.Minute).Unix(),
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acc-uuid-1",
		},
	})
	rawSessionJWE := "eyJhbGciOiJkaXIiLCJlbmMiOiJBMjU2R0NNIn0..nonce.cipher.tag"

	samplePDF := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
	var s3SawAuthHeader bool
	var s3SawCookieHeader bool
	var stripeSawAuthHeader bool
	var refreshCount int

	var stripeSrv *httptest.Server
	stripeSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/invoice_pdf_file_url/"):
			stripeSawAuthHeader = r.Header.Get("Authorization") != ""
			require.Equal(t, "https://invoice.stripe.com", r.Header.Get("Origin"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"file_url":"` + stripeSrv.URL + `/s3/Invoice-R44R5MEO-0001.pdf?sig=abc"}`))
		case strings.HasPrefix(r.URL.Path, "/s3/"):
			s3SawAuthHeader = r.Header.Get("Authorization") != ""
			s3SawCookieHeader = r.Header.Get("Cookie") != ""
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="Invoice-R44R5MEO-0001.pdf"; filename*=UTF-8''Invoice-R44R5MEO-0001.pdf`)
			_, _ = w.Write(samplePDF)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer stripeSrv.Close()

	chatGPTSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/session":
			refreshCount++
			if strings.Contains(r.Header.Get("Cookie"), "dead-session") {
				_, _ = w.Write([]byte(`{"accessToken":"` + expiredJWT + `","error":"RefreshAccessTokenError"}`))
				return
			}
			_, _ = w.Write([]byte(`{"accessToken":"` + validJWT + `","account":{"id":"acc-uuid-1"},"user":{"email":"buyer@example.com"}}`))
		case "/backend-api/accounts/check/v4-2023-04-27":
			require.Equal(t, "Bearer "+validJWT, r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"account_ordering":["acc-uuid-1"],"accounts":{"acc-uuid-1":{}}}`))
		case "/backend-api/payments/transaction-history":
			require.Equal(t, "Bearer "+validJWT, r.Header.Get("Authorization"))
			require.Equal(t, "acc-uuid-1", r.Header.Get("ChatGPT-Account-Id"))
			require.Equal(t, "acc-uuid-1", r.URL.Query().Get("account_id"))
			_, _ = w.Write([]byte(`{
				"transactions": [
					{
						"type": "invoice",
						"id": "in_test_001",
						"created_at": "2026-12-22T11:57:32Z",
						"amount": 89600,
						"currency": "sek",
						"status": "paid",
						"invoice_url": "` + stripeSrv.URL + `/i/acct_test/live_secret_xyz",
						"product": {"type": "subscription", "plan": "chatgptprolite"}
					},
					{
						"type": "invoice",
						"id": "in_no_url",
						"created_at": "2026-11-22T11:57:32Z",
						"amount": 86365,
						"currency": "clp",
						"status": "open",
						"invoice_url": "",
						"product": {"type": "subscription", "plan": "chatgptprolite"}
					}
				],
				"next_cursor": null
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer chatGPTSrv.Close()

	repo := newMemorySettingRepo(map[string]string{
		SettingKeyCDKRedeemEnabled: "true",
	})
	svc := newTestCDKService(repo, nil)
	svc.nowFn = func() time.Time { return now }
	svc.chatgptBaseURLForTest = chatGPTSrv.URL
	svc.stripeInvoiceDataURLForTest = stripeSrv.URL

	ctx := context.Background()

	// 1. Valid accessToken lists invoices without leaking invoice_url
	list, err := svc.ListAccountInvoices(ctx, json.RawMessage(`{"accessToken":"`+validJWT+`","account":{"id":"acc-uuid-1"},"user":{"email":"buyer@example.com"}}`))
	require.NoError(t, err)
	require.Equal(t, "buyer@example.com", list.AccountEmail)
	require.Len(t, list.Invoices, 2)
	require.Equal(t, "in_test_001", list.Invoices[0].ID)
	require.True(t, list.Invoices[0].Downloadable)
	require.False(t, list.Invoices[1].Downloadable)
	rawList, err := json.Marshal(list)
	require.NoError(t, err)
	require.NotContains(t, string(rawList), "invoice_url")
	require.NotContains(t, string(rawList), "live_secret_xyz")

	// 2. Expired accessToken automatically refreshes via sessionToken
	list2, err := svc.ListAccountInvoices(ctx, json.RawMessage(`{"accessToken":"`+expiredJWT+`","sessionToken":"`+rawSessionJWE+`"}`))
	require.NoError(t, err)
	require.Equal(t, 1, refreshCount)
	require.Len(t, list2.Invoices, 2)

	// 3. Raw JWE sessionToken JSON string also works
	list3, err := svc.ListAccountInvoices(ctx, json.RawMessage(`"__Secure-next-auth.session-token=`+rawSessionJWE+`"`))
	require.NoError(t, err)
	require.Equal(t, 2, refreshCount)
	require.Len(t, list3.Invoices, 2)

	// 4. RefreshAccessTokenError returns 422 SESSION_TOKEN_EXPIRED even on HTTP 200
	_, err = svc.ListAccountInvoices(ctx, json.RawMessage(`"dead-session"`))
	require.Error(t, err)
	require.Equal(t, http.StatusUnprocessableEntity, infraerrors.Code(err))
	require.Equal(t, "SESSION_TOKEN_EXPIRED", infraerrors.Reason(err))

	// 5. Download Invoice PDF streams purely in memory with no auth forwarded to Stripe/S3
	pdf, err := svc.DownloadAccountInvoicePDF(ctx, json.RawMessage(`{"accessToken":"`+validJWT+`"}`), "in_test_001")
	require.NoError(t, err)
	require.Equal(t, "Invoice-R44R5MEO-0001.pdf", pdf.Filename)
	require.Equal(t, samplePDF, pdf.Data)
	require.False(t, stripeSawAuthHeader)
	require.False(t, s3SawAuthHeader)
	require.False(t, s3SawCookieHeader)

	// 6. Missing or non-downloadable invoice returns 404 INVOICE_NOT_FOUND
	_, err = svc.DownloadAccountInvoicePDF(ctx, json.RawMessage(`{"accessToken":"`+validJWT+`"}`), "in_no_url")
	require.Equal(t, http.StatusNotFound, infraerrors.Code(err))
	require.Equal(t, "INVOICE_NOT_FOUND", infraerrors.Reason(err))

	_, err = svc.DownloadAccountInvoicePDF(ctx, json.RawMessage(`{"accessToken":"`+validJWT+`"}`), "in_missing")
	require.Equal(t, http.StatusNotFound, infraerrors.Code(err))
	require.Equal(t, "INVOICE_NOT_FOUND", infraerrors.Reason(err))

	// 7. Disabled feature flag returns 404 CDK_REDEEM_DISABLED
	repo.data[SettingKeyCDKRedeemEnabled] = "false"
	_, err = svc.ListAccountInvoices(ctx, json.RawMessage(`{"accessToken":"`+validJWT+`"}`))
	require.Equal(t, http.StatusNotFound, infraerrors.Code(err))
	require.Equal(t, "CDK_REDEEM_DISABLED", infraerrors.Reason(err))
}

func TestCDKAccountInvoice_SanitizeFilename(t *testing.T) {
	require.Equal(t, "Invoice-R44R5MEO-0001.pdf", sanitizeInvoicePDFFilename(`../dir/Invoice-R44R5MEO-0001.pdf`, "in_1"))
	require.Equal(t, "Invoice_bad_name.pdf", sanitizeInvoicePDFFilename(`Invoice"bad name`, "in_1"))
	require.Equal(t, "Invoice-in_123.pdf", sanitizeInvoicePDFFilename("", "in_123"))
}
