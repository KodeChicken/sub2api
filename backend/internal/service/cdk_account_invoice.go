package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/cdki"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	defaultChatGPTBaseURL       = "https://chatgpt.com"
	defaultStripeInvoiceDataURL = "https://invoicedata.stripe.com"
	chatGPTSessionCookieName    = "__Secure-next-auth.session-token"
	chatGPTInvoiceUserAgent     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	maxInvoiceJSONBytes         = 4 << 20
	maxInvoicePDFBytes          = 20 << 20
	maxInvoicePages             = 5
	maxInvoicePDFRedirects      = 3
	invoiceRequestTimeout       = 25 * time.Second
	invoicePDFDownloadTimeout   = 45 * time.Second
)

var (
	reInvoiceFilenameSafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	reUUIDLike            = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// CDKAccountInvoiceItem is the sanitized billing history item returned to the UI.
// Upstream Stripe hosted invoice URLs and secrets are intentionally never serialized.
type CDKAccountInvoiceItem struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"created_at"`
	Amount       int64  `json:"amount"`
	Currency     string `json:"currency"`
	Status       string `json:"status"`
	Plan         string `json:"plan,omitempty"`
	Downloadable bool   `json:"downloadable"`
}

// CDKAccountInvoiceList wraps the account's sanitized invoice list.
type CDKAccountInvoiceList struct {
	AccountEmail string                  `json:"account_email,omitempty"`
	Invoices     []CDKAccountInvoiceItem `json:"invoices"`
}

// CDKDownloadedInvoicePDF carries an Invoice PDF purely in memory (zero disk storage).
type CDKDownloadedInvoicePDF struct {
	Filename string
	Data     []byte
}

type chatGPTSessionCred struct {
	accessToken           string
	sessionToken          string
	accountID             string
	accountEmail          string
	hadExpiredAccessToken bool
	refreshed             bool
}

type parsedChatGPTInvoiceTx struct {
	item         CDKAccountInvoiceItem
	stripeAcct   string
	stripeSecret string
}

// ListAccountInvoices fetches the account's invoice history using a stateless ChatGPT session/token.
func (s *CDKRedeemService) ListAccountInvoices(ctx context.Context, rawSession json.RawMessage) (*CDKAccountInvoiceList, error) {
	if err := s.requireFeatureFlagEnabled(ctx); err != nil {
		return nil, err
	}
	cred, err := s.parseChatGPTSessionCredential(rawSession)
	if err != nil {
		return nil, err
	}
	txs, email, err := s.fetchChatGPTInvoiceTransactions(ctx, cred)
	if err != nil {
		return nil, err
	}
	items := make([]CDKAccountInvoiceItem, 0, len(txs))
	for _, tx := range txs {
		items = append(items, tx.item)
	}
	return &CDKAccountInvoiceList{
		AccountEmail: email,
		Invoices:     items,
	}, nil
}

// DownloadAccountInvoicePDF streams the requested (or latest downloadable) Stripe Invoice PDF in memory.
// It never writes PDF bytes or session credentials to disk, database, Redis, or audit logs.
func (s *CDKRedeemService) DownloadAccountInvoicePDF(ctx context.Context, rawSession json.RawMessage, invoiceID string) (*CDKDownloadedInvoicePDF, error) {
	if err := s.requireFeatureFlagEnabled(ctx); err != nil {
		return nil, err
	}
	cred, err := s.parseChatGPTSessionCredential(rawSession)
	if err != nil {
		return nil, err
	}
	txs, _, err := s.fetchChatGPTInvoiceTransactions(ctx, cred)
	if err != nil {
		return nil, err
	}

	targetID := strings.TrimSpace(invoiceID)
	var target *parsedChatGPTInvoiceTx
	for i := range txs {
		if targetID != "" {
			if txs[i].item.ID == targetID {
				target = &txs[i]
				break
			}
			continue
		}
		if txs[i].item.Downloadable {
			target = &txs[i]
			break
		}
	}
	if target == nil || !target.item.Downloadable {
		return nil, infraerrors.NotFound("INVOICE_NOT_FOUND", "invoice is not available")
	}

	fileURL, err := s.fetchStripeInvoicePDFURL(ctx, target.stripeAcct, target.stripeSecret)
	if err != nil {
		return nil, err
	}
	data, headerFilename, err := s.downloadStripeInvoicePDFBytes(ctx, fileURL)
	if err != nil {
		return nil, err
	}
	filename := sanitizeInvoicePDFFilename(headerFilename, target.item.ID)
	return &CDKDownloadedInvoicePDF{
		Filename: filename,
		Data:     data,
	}, nil
}

func (s *CDKRedeemService) requireFeatureFlagEnabled(ctx context.Context) error {
	if s == nil || s.settingRepo == nil {
		return ErrCDKRedeemDisabled
	}
	val, err := s.settingRepo.GetValue(ctx, SettingKeyCDKRedeemEnabled)
	if err != nil || val != "true" {
		return ErrCDKRedeemDisabled
	}
	return nil
}

func (s *CDKRedeemService) chatGPTBaseURL() string {
	if s != nil && strings.TrimSpace(s.chatgptBaseURLForTest) != "" {
		return strings.TrimRight(strings.TrimSpace(s.chatgptBaseURLForTest), "/")
	}
	return defaultChatGPTBaseURL
}

func (s *CDKRedeemService) stripeInvoiceDataBaseURL() string {
	if s != nil && strings.TrimSpace(s.stripeInvoiceDataURLForTest) != "" {
		return strings.TrimRight(strings.TrimSpace(s.stripeInvoiceDataURLForTest), "/")
	}
	return defaultStripeInvoiceDataURL
}

func (s *CDKRedeemService) invoiceHTTPClient(timeout time.Duration, checkRedirect func(*http.Request, []*http.Request) error) *http.Client {
	if s != nil && s.httpClientForTest != nil {
		client := *s.httpClientForTest
		if timeout > 0 {
			client.Timeout = timeout
		}
		if checkRedirect != nil {
			client.CheckRedirect = checkRedirect
		} else {
			client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			}
		}
		return &client
	}
	return cdki.NewSafeHTTPClient(timeout, s != nil && s.allowInsecureLocalForTest, checkRedirect)
}

func invalidSessionErr() error {
	return infraerrors.BadRequest("SESSION_TOKEN_INVALID", "invalid account session")
}

func expiredSessionErr() error {
	return infraerrors.New(http.StatusUnprocessableEntity, "SESSION_TOKEN_EXPIRED", "account session has expired, please sign in again")
}

func (s *CDKRedeemService) parseChatGPTSessionCredential(raw json.RawMessage) (*chatGPTSessionCred, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, invalidSessionErr()
	}

	cred := &chatGPTSessionCred{}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return nil, invalidSessionErr()
		}
		str = strings.TrimSpace(str)
		if str == "" {
			return nil, invalidSessionErr()
		}
		if strings.HasPrefix(str, "{") {
			if err := parseSessionJSONObject([]byte(str), cred); err != nil {
				return nil, err
			}
		} else {
			if err := assignRawToken(str, cred); err != nil {
				return nil, err
			}
		}
	} else if trimmed[0] == '{' {
		if err := parseSessionJSONObject(trimmed, cred); err != nil {
			return nil, err
		}
	} else {
		return nil, invalidSessionErr()
	}

	if cred.accessToken == "" && cred.sessionToken == "" {
		return nil, invalidSessionErr()
	}

	if cred.accessToken != "" {
		claims := decodeJWTClaims(cred.accessToken)
		if cred.accountID == "" {
			cred.accountID = claims.accountID
		}
		if cred.accountEmail == "" {
			cred.accountEmail = claims.email
		}
		if claims.exp > 0 && s.now().Unix() >= claims.exp-30 {
			cred.hadExpiredAccessToken = true
			cred.accessToken = ""
		}
	}

	return cred, nil
}

func parseSessionJSONObject(raw []byte, cred *chatGPTSessionCred) error {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return invalidSessionErr()
	}
	cred.accessToken = firstNonEmpty(stringField(obj, "accessToken"), stringField(obj, "access_token"))
	cred.sessionToken = firstNonEmpty(stringField(obj, "sessionToken"), stringField(obj, "session_token"))
	cred.accountID = firstNonEmpty(
		nestedStringField(obj, "account", "id"),
		stringField(obj, "account_id"),
		stringField(obj, "accountId"),
	)
	cred.accountEmail = firstNonEmpty(
		nestedStringField(obj, "user", "email"),
		stringField(obj, "account_email"),
		stringField(obj, "email"),
	)
	return nil
}

func assignRawToken(raw string, cred *chatGPTSessionCred) error {
	tok := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(tok), "bearer ") {
		tok = strings.TrimSpace(tok[7:])
	}
	if strings.HasPrefix(tok, chatGPTSessionCookieName+"=") {
		tok = strings.TrimSpace(strings.TrimPrefix(tok, chatGPTSessionCookieName+"="))
	}
	if tok == "" || strings.ContainsAny(tok, " \t\r\n") {
		return invalidSessionErr()
	}
	if isJWSJWT(tok) {
		cred.accessToken = tok
	} else {
		cred.sessionToken = tok
	}
	return nil
}

func isJWSJWT(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	var hdr map[string]any
	if err := json.Unmarshal(headerBytes, &hdr); err != nil || hdr == nil {
		return false
	}
	alg, ok := hdr["alg"].(string)
	if !ok || strings.TrimSpace(alg) == "" {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(alg), "dir")
}

type jwtSessionClaims struct {
	exp       int64
	accountID string
	email     string
}

func decodeJWTClaims(token string) jwtSessionClaims {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return jwtSessionClaims{}
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return jwtSessionClaims{}
	}
	var payload map[string]any
	if err := json.Unmarshal(payloadBytes, &payload); err != nil || payload == nil {
		return jwtSessionClaims{}
	}
	var out jwtSessionClaims
	if expVal, ok := payload["exp"].(float64); ok && expVal > 0 {
		out.exp = int64(expVal)
	}
	out.accountID = nestedStringField(payload, "https://api.openai.com/auth", "chatgpt_account_id")
	out.email = nestedStringField(payload, "https://api.openai.com/profile", "email")
	return out
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func nestedStringField(m map[string]any, parent, child string) string {
	sub, ok := m[parent].(map[string]any)
	if !ok || sub == nil {
		return ""
	}
	return stringField(sub, child)
}

func (s *CDKRedeemService) ensureChatGPTAccessToken(ctx context.Context, cred *chatGPTSessionCred) error {
	if cred.accessToken != "" {
		return nil
	}
	if cred.sessionToken == "" {
		if cred.hadExpiredAccessToken {
			return expiredSessionErr()
		}
		return invalidSessionErr()
	}
	return s.refreshChatGPTSession(ctx, cred)
}

func (s *CDKRedeemService) refreshChatGPTSession(ctx context.Context, cred *chatGPTSessionCred) error {
	if cred.sessionToken == "" {
		return expiredSessionErr()
	}
	endpoint := s.chatGPTBaseURL() + "/api/auth/session"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ErrCDKUpstreamUnavailable
	}
	req.Header.Set("Cookie", chatGPTSessionCookieName+"="+cred.sessionToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", chatGPTInvoiceUserAgent)

	client := s.invoiceHTTPClient(invoiceRequestTimeout, nil)
	//nolint:gosec // G704: endpoint is fixed to chatgpt.com (or unit-test override) with SSRF-safe dialer.
	resp, err := client.Do(req)
	if err != nil {
		return mapInvoiceTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		return invoiceRateLimitErr(resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return expiredSessionErr()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ErrCDKUpstreamUnavailable
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInvoiceJSONBytes))
	if err != nil {
		return ErrCDKUpstreamUnavailable
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return expiredSessionErr()
	}
	if errStr := stringField(obj, "error"); errStr != "" {
		return expiredSessionErr()
	}
	newToken := firstNonEmpty(stringField(obj, "accessToken"), stringField(obj, "access_token"))
	if newToken == "" {
		return expiredSessionErr()
	}
	claims := decodeJWTClaims(newToken)
	if claims.exp > 0 && s.now().Unix() >= claims.exp-5 {
		return expiredSessionErr()
	}
	cred.accessToken = newToken
	cred.refreshed = true
	if accID := firstNonEmpty(nestedStringField(obj, "account", "id"), claims.accountID); accID != "" {
		cred.accountID = accID
	}
	if email := firstNonEmpty(nestedStringField(obj, "user", "email"), claims.email); email != "" {
		cred.accountEmail = email
	}
	return nil
}

func (s *CDKRedeemService) resolveChatGPTAccountID(ctx context.Context, cred *chatGPTSessionCred) error {
	if cred.accountID != "" {
		return nil
	}
	endpoint := s.chatGPTBaseURL() + "/backend-api/accounts/check/v4-2023-04-27"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ErrCDKUpstreamUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+cred.accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", chatGPTInvoiceUserAgent)

	client := s.invoiceHTTPClient(invoiceRequestTimeout, nil)
	//nolint:gosec // G704: endpoint is fixed to chatgpt.com (or unit-test override) with SSRF-safe dialer.
	resp, err := client.Do(req)
	if err != nil {
		return mapInvoiceTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		return invoiceRateLimitErr(resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return expiredSessionErr()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ErrCDKUpstreamUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInvoiceJSONBytes))
	if err != nil {
		return ErrCDKUpstreamUnavailable
	}
	var payload struct {
		AccountOrdering []string                   `json:"account_ordering"`
		Accounts        map[string]json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ErrCDKUpstreamUnavailable
	}
	for _, id := range payload.AccountOrdering {
		id = strings.TrimSpace(id)
		if id != "" && !strings.EqualFold(id, "default") {
			cred.accountID = id
			return nil
		}
	}
	var fallback string
	for id := range payload.Accounts {
		id = strings.TrimSpace(id)
		if id == "" || strings.EqualFold(id, "default") {
			continue
		}
		if reUUIDLike.MatchString(id) {
			cred.accountID = id
			return nil
		}
		if fallback == "" {
			fallback = id
		}
	}
	if fallback != "" {
		cred.accountID = fallback
		return nil
	}
	return ErrCDKUpstreamUnavailable
}

func (s *CDKRedeemService) fetchChatGPTInvoiceTransactions(ctx context.Context, cred *chatGPTSessionCred) ([]parsedChatGPTInvoiceTx, string, error) {
	if err := s.ensureChatGPTAccessToken(ctx, cred); err != nil {
		return nil, "", err
	}
	if err := s.resolveChatGPTAccountID(ctx, cred); err != nil {
		// If accessToken looked valid locally but was revoked server-side, try refreshing once via sessionToken.
		if errors.Is(err, expiredSessionErr()) || infraerrors.Reason(err) == "SESSION_TOKEN_EXPIRED" {
			if !cred.refreshed && cred.sessionToken != "" {
				if rErr := s.refreshChatGPTSession(ctx, cred); rErr != nil {
					return nil, "", rErr
				}
				if err2 := s.resolveChatGPTAccountID(ctx, cred); err2 != nil {
					return nil, "", err2
				}
			} else {
				return nil, "", err
			}
		} else {
			return nil, "", err
		}
	}

	client := s.invoiceHTTPClient(invoiceRequestTimeout, nil)
	seenCursors := map[string]struct{}{}
	cursor := ""
	results := make([]parsedChatGPTInvoiceTx, 0)
	retriedAfterRefresh := false

	for page := 0; page < maxInvoicePages; page++ {
		endpoint := s.chatGPTBaseURL() + "/backend-api/payments/transaction-history?account_id=" + url.QueryEscape(cred.accountID)
		if cursor != "" {
			endpoint += "&cursor=" + url.QueryEscape(cursor)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, "", ErrCDKUpstreamUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+cred.accessToken)
		req.Header.Set("ChatGPT-Account-Id", cred.accountID)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", chatGPTInvoiceUserAgent)

		//nolint:gosec // G704: endpoint is fixed to chatgpt.com (or unit-test override) with SSRF-safe dialer.
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", mapInvoiceTransportError(err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxInvoiceJSONBytes))
		retryAfter := resp.Header.Get("Retry-After")
		statusCode := resp.StatusCode
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, "", ErrCDKUpstreamUnavailable
		}

		if statusCode == http.StatusUnauthorized && page == 0 && !retriedAfterRefresh && !cred.refreshed && cred.sessionToken != "" {
			retriedAfterRefresh = true
			if rErr := s.refreshChatGPTSession(ctx, cred); rErr != nil {
				return nil, "", rErr
			}
			page--
			continue
		}
		if statusCode == http.StatusTooManyRequests {
			return nil, "", invoiceRateLimitErr(retryAfter)
		}
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
			return nil, "", expiredSessionErr()
		}
		if statusCode < 200 || statusCode >= 300 {
			return nil, "", ErrCDKUpstreamUnavailable
		}

		var payload struct {
			Transactions []struct {
				Type       string `json:"type"`
				ID         string `json:"id"`
				CreatedAt  string `json:"created_at"`
				Amount     int64  `json:"amount"`
				Currency   string `json:"currency"`
				Status     string `json:"status"`
				InvoiceURL string `json:"invoice_url"`
				Product    *struct {
					Type string `json:"type"`
					Plan string `json:"plan"`
				} `json:"product"`
			} `json:"transactions"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, "", ErrCDKUpstreamUnavailable
		}

		for _, tx := range payload.Transactions {
			id := strings.TrimSpace(tx.ID)
			if id == "" {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(tx.Type), "invoice") && !strings.HasPrefix(id, "in_") {
				continue
			}
			plan := ""
			if tx.Product != nil {
				plan = sanitizeWhiteLabelText(tx.Product.Plan)
			}
			acct, secret, ok := s.parseStripeHostedInvoiceURL(tx.InvoiceURL)
			results = append(results, parsedChatGPTInvoiceTx{
				item: CDKAccountInvoiceItem{
					ID:           id,
					CreatedAt:    strings.TrimSpace(tx.CreatedAt),
					Amount:       tx.Amount,
					Currency:     strings.ToLower(strings.TrimSpace(tx.Currency)),
					Status:       strings.ToLower(strings.TrimSpace(tx.Status)),
					Plan:         plan,
					Downloadable: ok,
				},
				stripeAcct:   acct,
				stripeSecret: secret,
			})
		}

		if payload.NextCursor == nil {
			break
		}
		next := strings.TrimSpace(*payload.NextCursor)
		if next == "" {
			break
		}
		if _, seen := seenCursors[next]; seen {
			break
		}
		seenCursors[next] = struct{}{}
		cursor = next
	}

	return results, cred.accountEmail, nil
}

func (s *CDKRedeemService) parseStripeHostedInvoiceURL(rawURL string) (string, string, bool) {
	allowLocal := s != nil && s.allowInsecureLocalForTest
	u, err := cdki.ValidateExternalURL(rawURL, allowLocal, func(host string) bool {
		if allowLocal {
			return true
		}
		return host == "invoice.stripe.com"
	})
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "i" {
		return "", "", false
	}
	acct := strings.TrimSpace(parts[1])
	secret := strings.TrimSpace(parts[2])
	if acct == "" || secret == "" {
		return "", "", false
	}
	return acct, secret, true
}

func (s *CDKRedeemService) allowStripePDFHost(host string) bool {
	if s != nil && s.allowInsecureLocalForTest {
		return true
	}
	return host == "stripe.com" ||
		strings.HasSuffix(host, ".stripe.com") ||
		strings.HasSuffix(host, ".amazonaws.com")
}

func (s *CDKRedeemService) fetchStripeInvoicePDFURL(ctx context.Context, acct, secret string) (string, error) {
	endpoint := s.stripeInvoiceDataBaseURL() + "/invoice_pdf_file_url/" + url.PathEscape(acct) + "/" + url.PathEscape(secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", ErrCDKUpstreamUnavailable
	}
	// Never forward ChatGPT Authorization or Cookie headers to Stripe.
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://invoice.stripe.com")
	req.Header.Set("Referer", "https://invoice.stripe.com/")
	req.Header.Set("User-Agent", chatGPTInvoiceUserAgent)

	client := s.invoiceHTTPClient(invoiceRequestTimeout, nil)
	//nolint:gosec // G704: endpoint is fixed to invoicedata.stripe.com (or unit-test override) with SSRF-safe dialer.
	resp, err := client.Do(req)
	if err != nil {
		return "", mapInvoiceTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return "", infraerrors.NotFound("INVOICE_NOT_FOUND", "invoice is not available")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", invoiceRateLimitErr(resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", ErrCDKUpstreamUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInvoiceJSONBytes))
	if err != nil {
		return "", ErrCDKUpstreamUnavailable
	}
	var payload struct {
		FileURL string `json:"file_url"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", ErrCDKUpstreamUnavailable
	}
	fileURL := strings.TrimSpace(payload.FileURL)
	if _, err := cdki.ValidateExternalURL(fileURL, s != nil && s.allowInsecureLocalForTest, s.allowStripePDFHost); err != nil {
		return "", ErrCDKUpstreamUnavailable
	}
	return fileURL, nil
}

func (s *CDKRedeemService) downloadStripeInvoicePDFBytes(ctx context.Context, fileURL string) ([]byte, string, error) {
	allowLocal := s != nil && s.allowInsecureLocalForTest
	checkRedirect := func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxInvoicePDFRedirects {
			return errors.New("too many redirects")
		}
		if _, err := cdki.ValidateExternalURL(req.URL.String(), allowLocal, s.allowStripePDFHost); err != nil {
			return err
		}
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, "", ErrCDKUpstreamUnavailable
	}
	// AWS S3 presigned URLs reject Authorization headers; send only User-Agent.
	req.Header.Set("User-Agent", chatGPTInvoiceUserAgent)

	client := s.invoiceHTTPClient(invoicePDFDownloadTimeout, checkRedirect)
	//nolint:gosec // G704: fileURL and every redirect target are validated via cdki.ValidateExternalURL.
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", mapInvoiceTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, "", infraerrors.NotFound("INVOICE_NOT_FOUND", "invoice is not available")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "", invoiceRateLimitErr(resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", ErrCDKUpstreamUnavailable
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxInvoicePDFBytes+1))
	if err != nil || len(data) > maxInvoicePDFBytes || len(data) < 8 || !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, "", ErrCDKUpstreamUnavailable
	}

	headerFilename := ""
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, pErr := mime.ParseMediaType(cd); pErr == nil {
			headerFilename = strings.TrimSpace(params["filename"])
		}
	}
	return data, headerFilename, nil
}

func sanitizeInvoicePDFFilename(headerFilename, invoiceID string) string {
	candidate := strings.TrimSpace(headerFilename)
	if candidate == "" {
		id := reInvoiceFilenameSafe.ReplaceAllString(strings.TrimSpace(invoiceID), "_")
		id = strings.Trim(id, "._-")
		if id == "" {
			id = "document"
		}
		candidate = "Invoice-" + id + ".pdf"
	}
	// Strip any path segments before sanitizing characters.
	if idx := strings.LastIndexAny(candidate, `/\`); idx >= 0 {
		candidate = candidate[idx+1:]
	}
	candidate = reInvoiceFilenameSafe.ReplaceAllString(candidate, "_")
	candidate = strings.Trim(candidate, "._-")
	if candidate == "" {
		candidate = "Invoice.pdf"
	}
	if !strings.HasSuffix(strings.ToLower(candidate), ".pdf") {
		candidate += ".pdf"
	}
	if len(candidate) > 120 {
		base := strings.TrimSuffix(candidate, ".pdf")
		if len(base) > 116 {
			base = base[:116]
		}
		candidate = base + ".pdf"
	}
	return candidate
}

func mapInvoiceTransportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return infraerrors.GatewayTimeout("CDK_UPSTREAM_TIMEOUT", "redemption service timed out, please try again")
	}
	return ErrCDKUpstreamUnavailable
}

func invoiceRateLimitErr(rawRetryAfter string) error {
	appErr := infraerrors.TooManyRequests("RATE_LIMITED", "too many requests, please retry later")
	if trimmed := strings.TrimSpace(rawRetryAfter); trimmed != "" {
		if secs, err := strconv.Atoi(trimmed); err == nil && secs > 0 {
			return appErr.WithMetadata(map[string]string{"retry_after": strconv.Itoa(secs)})
		}
	}
	return appErr
}
