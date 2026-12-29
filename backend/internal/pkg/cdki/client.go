package cdki

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var blockedHostnames = map[string]struct{}{
	"localhost":                  {},
	"localhost.localdomain":      {},
	"metadata":                   {},
	"metadata.google.internal":   {},
	"metadata.goog":              {},
	"instance-data":              {},
	"instance-data.ec2.internal": {},
}

var blockedCIDRs = mustParseCIDRs([]string{
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"::/128",
	"::1/128",
	"fc00::/7",
	"fe80::/10",
})

func mustParseCIDRs(cidrs []string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		_, ipNet, err := net.ParseCIDR(raw)
		if err != nil {
			panic("cdki: invalid CIDR " + raw + ": " + err.Error())
		}
		out = append(out, ipNet)
	}
	return out
}

func isBlockedHostname(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return true
	}
	if _, ok := blockedHostnames[h]; ok {
		return true
	}
	return strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal")
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	for _, n := range blockedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ValidateBaseURL validates the upstream base URL syntax and SSRF constraints.
func ValidateBaseURL(rawURL string, allowInsecureLocal bool) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", ErrInvalidBaseURL
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrInvalidBaseURL
	}
	scheme := strings.ToLower(u.Scheme)
	if allowInsecureLocal {
		if scheme != "http" && scheme != "https" {
			return "", ErrInvalidBaseURL
		}
	} else {
		if scheme != "https" {
			return "", ErrInvalidBaseURL
		}
		host := u.Hostname()
		if isBlockedHostname(host) {
			return "", ErrInvalidBaseURL
		}
		if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
			return "", ErrInvalidBaseURL
		}
	}
	u.Scheme = scheme
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u.String(), nil
}

// NormalizeBaseURL substitutes DefaultBaseURL when rawURL is empty and validates the result.
func NormalizeBaseURL(rawURL string, allowInsecureLocal bool) (string, error) {
	if strings.TrimSpace(rawURL) == "" {
		return ValidateBaseURL(DefaultBaseURL, allowInsecureLocal)
	}
	return ValidateBaseURL(rawURL, allowInsecureLocal)
}

// ValidateExternalURL parses and validates an external HTTP(S) URL against SSRF constraints
// and an optional host allowlist predicate.
func ValidateExternalURL(rawURL string, allowInsecureLocal bool, allowHost func(host string) bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, ErrInvalidBaseURL
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, ErrInvalidBaseURL
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" {
		return nil, ErrInvalidBaseURL
	}
	if allowInsecureLocal {
		if scheme != "http" && scheme != "https" {
			return nil, ErrInvalidBaseURL
		}
	} else {
		if scheme != "https" {
			return nil, ErrInvalidBaseURL
		}
		if isBlockedHostname(host) {
			return nil, ErrInvalidBaseURL
		}
		if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
			return nil, ErrInvalidBaseURL
		}
	}
	if allowHost != nil && !allowHost(host) {
		return nil, ErrInvalidBaseURL
	}
	u.Scheme = scheme
	return u, nil
}

// NewSafeHTTPClient builds an HTTP client with SSRF-safe DNS/IP dialing and redirect handling.
func NewSafeHTTPClient(timeout time.Duration, allowInsecureLocal bool, checkRedirect func(req *http.Request, via []*http.Request) error) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
	}
	if allowInsecureLocal {
		transport.DialContext = dialer.DialContext
	} else {
		transport.DialContext = safeDialContext(dialer)
	}
	if checkRedirect == nil {
		checkRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     transport,
		CheckRedirect: checkRedirect,
	}
}

func safeDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if isBlockedHostname(host) {
			return nil, &net.AddrError{Err: "blocked by SSRF policy", Addr: host}
		}
		if ip := net.ParseIP(host); ip != nil {
			if isBlockedIP(ip) {
				return nil, &net.AddrError{Err: "blocked by SSRF policy", Addr: ip.String()}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(addrs) == 0 {
			return nil, &net.AddrError{Err: "no addresses for host", Addr: host}
		}
		var lastErr error
		for _, a := range addrs {
			if isBlockedIP(a.IP) {
				lastErr = &net.AddrError{Err: "blocked by SSRF policy", Addr: a.IP.String()}
				continue
			}
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr == nil {
			lastErr = &net.AddrError{Err: "no usable addresses", Addr: host}
		}
		return nil, lastErr
	}
}

// Option customizes a Client.
type Option func(*clientConfig)

type clientConfig struct {
	httpClient         *http.Client
	timeout            time.Duration
	allowInsecureLocal bool
}

// WithHTTPClient overrides the underlying HTTP client.
func WithHTTPClient(c *http.Client) Option {
	return func(cfg *clientConfig) {
		cfg.httpClient = c
	}
}

// WithTimeout sets the request timeout used when constructing the default HTTP client.
func WithTimeout(d time.Duration) Option {
	return func(cfg *clientConfig) {
		if d > 0 {
			cfg.timeout = d
		}
	}
}

// WithAllowInsecureLocalForTest relaxes HTTPS and private/loopback blocking for httptest servers only.
func WithAllowInsecureLocalForTest() Option {
	return func(cfg *clientConfig) {
		cfg.allowInsecureLocal = true
	}
}

// Client calls the AICDK Open API 2.0.0 endpoints.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

// NewClient constructs a validated upstream API client.
func NewClient(baseURL, apiKey string, opts ...Option) (*Client, error) {
	cfg := &clientConfig{
		timeout: DefaultTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	normalizedBaseURL, err := NormalizeBaseURL(baseURL, cfg.allowInsecureLocal)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, ErrEmptyAPIKey
	}

	httpClient := cfg.httpClient
	if httpClient == nil {
		dialer := &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		transport := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: cfg.timeout,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
		}
		if cfg.allowInsecureLocal {
			transport.DialContext = dialer.DialContext
		} else {
			transport.DialContext = safeDialContext(dialer)
		}
		httpClient = &http.Client{
			Timeout:   cfg.timeout,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Client{
		baseURL:    normalizedBaseURL,
		apiKey:     key,
		httpClient: httpClient,
	}, nil
}

// GetApplication calls GET /application.
func (c *Client) GetApplication(ctx context.Context) (*ApplicationInfo, error) {
	var out ApplicationInfo
	if _, _, err := c.doJSON(ctx, http.MethodGet, "/application", "", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PreviewRedemption calls POST /redemptions/previews.
func (c *Client) PreviewRedemption(ctx context.Context, code string) (*RedemptionPreview, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrEmptyCode
	}
	var out RedemptionPreview
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/redemptions/previews", "", map[string]string{"code": code}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PreflightRedemption calls POST /redemptions/preflights.
func (c *Client) PreflightRedemption(ctx context.Context, redemptionToken string, sessionJSON json.RawMessage) (*RedemptionPreflight, error) {
	token := strings.TrimSpace(redemptionToken)
	if token == "" {
		return nil, &APIError{StatusCode: http.StatusBadRequest, Code: "INVALID_REDEMPTION_TOKEN"}
	}
	session, err := NormalizeSessionJSON(sessionJSON)
	if err != nil {
		return nil, err
	}
	payload := struct {
		RedemptionToken string          `json:"redemption_token"`
		Session         json.RawMessage `json:"session"`
	}{
		RedemptionToken: token,
		Session:         session,
	}
	var out RedemptionPreflight
	retryAfter, _, err := c.doJSON(ctx, http.MethodPost, "/redemptions/preflights", "", payload, &out)
	if err != nil {
		return nil, err
	}
	if out.RetryAfter <= 0 && retryAfter > 0 {
		out.RetryAfter = retryAfter
	}
	return &out, nil
}

// SubmitRedemption calls POST /redemptions (202 Accepted).
func (c *Client) SubmitRedemption(ctx context.Context, idempotencyKey string, req SubmitRedemptionRequest) (*Redemption, error) {
	reqCopy := req
	reqCopy.PreflightToken = strings.TrimSpace(reqCopy.PreflightToken)
	reqCopy.ClientRequestID = strings.TrimSpace(reqCopy.ClientRequestID)
	reqCopy.BillingName = strings.TrimSpace(reqCopy.BillingName)
	if reqCopy.PreflightToken == "" {
		return nil, &APIError{StatusCode: http.StatusBadRequest, Code: "INVALID_PREFLIGHT_TOKEN"}
	}
	if reqCopy.ClientRequestID == "" {
		return nil, &APIError{StatusCode: http.StatusBadRequest, Code: "INVALID_CLIENT_REQUEST_ID"}
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/redemptions", idempotencyKey, reqCopy, &raw); err != nil {
		return nil, err
	}
	return decodeRedemption(raw)
}

// GetRedemption calls GET /redemptions/{id}.
func (c *Client) GetRedemption(ctx context.Context, id string) (*Redemption, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodGet, "/redemptions/"+url.PathEscape(safeID), "", nil, &raw); err != nil {
		return nil, err
	}
	return decodeRedemption(raw)
}

// RefreshAccountSession calls PUT /redemptions/{id}/account-session.
func (c *Client) RefreshAccountSession(ctx context.Context, id, idempotencyKey string, sessionJSON json.RawMessage) (*Redemption, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, err
	}
	session, err := NormalizeSessionJSON(sessionJSON)
	if err != nil {
		return nil, err
	}
	payload := struct {
		Session json.RawMessage `json:"session"`
	}{
		Session: session,
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodPut, "/redemptions/"+url.PathEscape(safeID)+"/account-session", idempotencyKey, payload, &raw); err != nil {
		return nil, err
	}
	return decodeRedemption(raw)
}

// CancelRedemption calls POST /redemptions/{id}/cancellations (202 Accepted).
func (c *Client) CancelRedemption(ctx context.Context, id, idempotencyKey string) (*Redemption, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/redemptions/"+url.PathEscape(safeID)+"/cancellations", idempotencyKey, nil, &raw); err != nil {
		return nil, err
	}
	return decodeRedemption(raw)
}

// GetInvoice calls GET /redemptions/{id}/invoice.
func (c *Client) GetInvoice(ctx context.Context, id string) (*Invoice, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodGet, "/redemptions/"+url.PathEscape(safeID)+"/invoice", "", nil, &raw); err != nil {
		return nil, err
	}
	return decodeInvoice(raw)
}

// CreateVerificationSession calls POST /redemptions/{id}/verification-sessions.
func (c *Client) CreateVerificationSession(ctx context.Context, id string) (*VerificationSession, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/redemptions/"+url.PathEscape(safeID)+"/verification-sessions", "", nil, &raw); err != nil {
		return nil, err
	}
	return decodeVerificationSession(raw)
}

// GetVerificationCode calls GET /redemptions/{id}/verification-code.
// An upstream HTTP 404 is treated as "code not yet arrived" (nil, false, nil).
func (c *Client) GetVerificationCode(ctx context.Context, id string) (*VerificationCode, bool, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, false, err
	}
	var out VerificationCode
	if _, _, err := c.doJSON(ctx, http.MethodGet, "/redemptions/"+url.PathEscape(safeID)+"/verification-code", "", nil, &out); err != nil {
		if IsNotFound(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &out, true, nil
}

// SubmitVerificationResult calls POST /redemptions/{id}/verification-results.
func (c *Client) SubmitVerificationResult(ctx context.Context, id string) (*Redemption, error) {
	safeID, err := normalizeOrderID(id)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/redemptions/"+url.PathEscape(safeID)+"/verification-results", "", nil, &raw); err != nil {
		return nil, err
	}
	return decodeRedemption(raw)
}

// QueryCode calls POST /code-queries.
func (c *Client) QueryCode(ctx context.Context, code string) (*CodeLookup, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrEmptyCode
	}
	var raw json.RawMessage
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/code-queries", "", map[string]string{"code": code}, &raw); err != nil {
		return nil, err
	}
	return decodeCodeLookup(raw)
}

// BatchQueryCodes calls POST /code-batch-queries for 1..100 codes.
func (c *Client) BatchQueryCodes(ctx context.Context, codes []string) (*BatchCodeLookup, error) {
	if len(codes) == 0 || len(codes) > MaxBatchQueryCodes {
		return nil, ErrInvalidBatchSize
	}
	normalized := make([]string, 0, len(codes))
	for _, code := range codes {
		trimmed := strings.TrimSpace(code)
		if trimmed != "" {
			normalized = append(normalized, trimmed)
		}
	}
	if len(normalized) == 0 || len(normalized) > MaxBatchQueryCodes {
		return nil, ErrInvalidBatchSize
	}
	var out BatchCodeLookup
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/code-batch-queries", "", map[string][]string{"codes": normalized}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CheckAccount calls POST /account-checks.
func (c *Client) CheckAccount(ctx context.Context, sessionJSON json.RawMessage) (*AccountCheck, error) {
	session, err := NormalizeSessionJSON(sessionJSON)
	if err != nil {
		return nil, err
	}
	payload := struct {
		Session json.RawMessage `json:"session"`
	}{
		Session: session,
	}
	var out AccountCheck
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/account-checks", "", payload, &out); err != nil {
		return nil, err
	}
	if out.Subscription != nil {
		if out.Subscription.Offers != nil && out.Subscription.Offers.Plus50PercentDiscount != nil {
			out.Plus50PercentDiscount = *out.Subscription.Offers.Plus50PercentDiscount
		}
		if out.Subscription.Upgrade != nil {
			out.Upgrade = *out.Subscription.Upgrade
		}
	}
	return &out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path, idempotencyKey string, reqBody any, out any) (int, int, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		encoded, err := json.Marshal(reqBody)
		if err != nil {
			return 0, 0, errors.New("encode upstream request failed")
		}
		bodyReader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, 0, errors.New("build upstream request failed")
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key := strings.TrimSpace(idempotencyKey); key != "" {
		req.Header.Set("Idempotency-Key", key)
	}

	//nolint:gosec // G704: base URL and resolved dial IPs are validated against SSRF policy in NewClient.
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, 0, sanitizeTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return retryAfter, resp.StatusCode, errors.New("read upstream response failed")
	}

	var env Envelope[json.RawMessage]
	if len(bytes.TrimSpace(body)) == 0 {
		if resp.StatusCode >= http.StatusBadRequest {
			return retryAfter, resp.StatusCode, &APIError{
				StatusCode: resp.StatusCode,
				Code:       fmt.Sprintf("HTTP_%d", resp.StatusCode),
				RetryAfter: retryAfter,
			}
		}
		return retryAfter, resp.StatusCode, nil
	}

	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode >= http.StatusBadRequest {
			return retryAfter, resp.StatusCode, &APIError{
				StatusCode: resp.StatusCode,
				Code:       fmt.Sprintf("HTTP_%d", resp.StatusCode),
				RetryAfter: retryAfter,
			}
		}
		return retryAfter, resp.StatusCode, &APIError{
			StatusCode: http.StatusBadGateway,
			Code:       "INVALID_UPSTREAM_RESPONSE",
			RetryAfter: retryAfter,
		}
	}

	if resp.StatusCode >= http.StatusBadRequest || !env.OK {
		apiErr := &APIError{
			StatusCode: resp.StatusCode,
			RequestID:  env.RequestID,
			RetryAfter: retryAfter,
		}
		if env.Error != nil {
			apiErr.Code = strings.TrimSpace(env.Error.Code)
			apiErr.Message = env.Error.Message
			apiErr.Uncertain = env.Error.Uncertain
		}
		if apiErr.Code == "" {
			apiErr.Code = fmt.Sprintf("HTTP_%d", resp.StatusCode)
		}
		if apiErr.StatusCode < http.StatusBadRequest {
			apiErr.StatusCode = http.StatusBadGateway
		}
		return retryAfter, apiErr.StatusCode, apiErr
	}

	if out != nil && len(bytes.TrimSpace(env.Data)) > 0 && !bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return retryAfter, resp.StatusCode, &APIError{
				StatusCode: http.StatusBadGateway,
				Code:       "INVALID_UPSTREAM_RESPONSE",
				RetryAfter: retryAfter,
			}
		}
	}
	return retryAfter, resp.StatusCode, nil
}

func sanitizeTransportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("upstream request timed out: %w", context.DeadlineExceeded)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("upstream request canceled: %w", context.Canceled)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("upstream request timed out: %w", context.DeadlineExceeded)
	}
	return errors.New("upstream request failed")
}

func parseRetryAfter(raw string) int {
	val := strings.TrimSpace(raw)
	if val == "" {
		return 0
	}
	if secs, err := strconv.Atoi(val); err == nil {
		if secs > 0 {
			return secs
		}
		return 0
	}
	if t, err := http.ParseTime(val); err == nil {
		diff := int(time.Until(t).Round(time.Second).Seconds())
		if diff > 0 {
			return diff
		}
	}
	return 0
}

func unwrapNestedObject(raw json.RawMessage, keys ...string) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return trimmed
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return trimmed
	}
	for _, key := range keys {
		if nested, ok := fields[key]; ok {
			nt := bytes.TrimSpace(nested)
			if len(nt) > 0 && nt[0] == '{' {
				return nt
			}
		}
	}
	return trimmed
}

func decodeRedemption(raw json.RawMessage) (*Redemption, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	var out Redemption
	if err := json.Unmarshal(unwrapNestedObject(raw, "order", "redemption"), &out); err != nil {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	return &out, nil
}

func decodeInvoice(raw json.RawMessage) (*Invoice, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	var out Invoice
	if err := json.Unmarshal(unwrapNestedObject(raw, "invoice"), &out); err != nil {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	return &out, nil
}

func decodeVerificationSession(raw json.RawMessage) (*VerificationSession, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	var out VerificationSession
	if err := json.Unmarshal(unwrapNestedObject(raw, "verification_session"), &out); err != nil {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	return &out, nil
}

func decodeCodeLookup(raw json.RawMessage) (*CodeLookup, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	var out CodeLookup
	if err := json.Unmarshal(unwrapNestedObject(raw, "lookup"), &out); err != nil {
		return nil, &APIError{StatusCode: http.StatusBadGateway, Code: "INVALID_UPSTREAM_RESPONSE"}
	}
	if out.Order == nil && out.Redemption != nil {
		out.Order = out.Redemption
	}
	if out.Order == nil && strings.TrimSpace(out.ID) != "" {
		out.Order = &Redemption{
			ID:               out.ID,
			Status:           out.Status,
			AccountEmail:     out.AccountEmail,
			Product:          out.Product,
			Plan:             out.Plan,
			PlanID:           out.PlanID,
			ClientRequestID:  out.ClientRequestID,
			CanResubmit:      out.CanResubmit,
			CanUpdateSession: out.CanUpdateSession,
			RequiredAction:   out.RequiredAction,
			RequiresAction:   out.RequiresAction,
			Result:           out.Result,
			ResultErrorCode:  out.ResultErrorCode,
			CreatedAt:        out.CreatedAt,
			UpdatedAt:        out.UpdatedAt,
			Version:          out.Version,
		}
	}
	return &out, nil
}
