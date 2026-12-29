package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/cdki"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// DefaultCDKRedeemAPIBaseURL is the default upstream API base URL for CDK redemption.
const DefaultCDKRedeemAPIBaseURL = cdki.DefaultBaseURL

const (
	cdkOrderTokenTTL    = 24 * time.Hour
	cdkOrderTokenDomain = "cdk-order:v1:"
	cdkMinIdemKeyLen    = 8
	cdkMaxIdemKeyLen    = 128
)

var (
	allowedCDKBillingStates = map[string]struct{}{
		"AK": {},
		"DE": {},
		"MT": {},
		"NH": {},
		"OR": {},
	}

	reCDKVendorURL   = regexp.MustCompile(`(?i)https?://[^\s"'<>]*(?:cdki\.link|aicdk|getcodex)[^\s"'<>]*`)
	reCDKVendorTerms = regexp.MustCompile(`(?i)\b(?:cdki\.link|aicdk|getcodex|cdki)\b`)
	reCDKEnumCode    = regexp.MustCompile(`^[A-Z0-9_]{1,64}$`)
	reMultiSpace     = regexp.MustCompile(`\s{2,}`)

	// ErrCDKRedeemDisabled is returned when the CDK redemption feature flag is off.
	ErrCDKRedeemDisabled = infraerrors.NotFound("CDK_REDEEM_DISABLED", "CDK redemption is not enabled")
	// ErrCDKRedeemNotConfigured is returned when the feature is enabled without a usable upstream API key.
	ErrCDKRedeemNotConfigured = infraerrors.ServiceUnavailable("CDK_REDEEM_NOT_CONFIGURED", "CDK redemption service is not configured")
	// ErrCDKOrderTokenInvalid is returned when X-CDK-Order-Token is missing, expired, malformed, or mismatched.
	ErrCDKOrderTokenInvalid = infraerrors.Forbidden("CDK_ORDER_TOKEN_INVALID", "invalid or expired order access token")
	// ErrCDKUpstreamUnavailable is returned for upstream auth/connectivity failures without ever exposing HTTP 401.
	ErrCDKUpstreamUnavailable = infraerrors.ServiceUnavailable("CDK_UPSTREAM_UNAVAILABLE", "redemption service is temporarily unavailable")
)

// CDKRedeemService proxies stateless white-label CDK redemption operations to the configured upstream.
type CDKRedeemService struct {
	settingRepo               SettingRepository
	encryptor                 SecretEncryptor
	cfg                       *config.Config
	settingService            *SettingService
	hmacKey                   []byte
	nowFn                     func() time.Time
	allowInsecureLocalForTest   bool
	httpClientForTest           *http.Client
	chatgptBaseURLForTest       string
	stripeInvoiceDataURLForTest string
}

// NewCDKRedeemService creates a CDKRedeemService wired with settings storage, encryption, and HMAC key derivation.
func NewCDKRedeemService(
	settingRepo SettingRepository,
	encryptor SecretEncryptor,
	cfg *config.Config,
	settingService *SettingService,
) *CDKRedeemService {
	var key [sha256.Size]byte
	if cfg != nil && strings.TrimSpace(cfg.JWT.Secret) != "" {
		key = sha256.Sum256([]byte("sub2api:cdk-order-token:v1:" + cfg.JWT.Secret))
	} else {
		var randomSeed [sha256.Size]byte
		_, _ = rand.Read(randomSeed[:])
		key = sha256.Sum256(randomSeed[:])
	}
	return &CDKRedeemService{
		settingRepo:    settingRepo,
		encryptor:      encryptor,
		cfg:            cfg,
		settingService: settingService,
		hmacKey:        key[:],
		nowFn:          time.Now,
	}
}

// WithAllowInsecureLocalForTest enables local HTTP httptest upstreams in unit tests.
func (s *CDKRedeemService) WithAllowInsecureLocalForTest() *CDKRedeemService {
	if s != nil {
		s.allowInsecureLocalForTest = true
	}
	return s
}

// CDKPreview is the white-label preview payload returned by POST /previews.
type CDKPreview struct {
	RedemptionToken string         `json:"redemption_token"`
	CredentialType  string         `json:"credential_type"`
	Product         string         `json:"product,omitempty"`
	Plan            string         `json:"plan,omitempty"`
	PlanID          string         `json:"plan_id,omitempty"`
	Title           string         `json:"title,omitempty"`
	ExpiresAt       *string `json:"expires_at,omitempty"`
	RawSummary      string  `json:"raw_summary,omitempty"`
}

// CDKPreflight is the white-label preflight payload returned by POST /preflights.
// Upstream quote/amount_minor/currency fields are intentionally excluded.
type CDKPreflight struct {
	Status          string `json:"status"`
	RetryAfter      int    `json:"retry_after,omitempty"`
	PreflightToken  string `json:"preflight_token,omitempty"`
	AccountEmail    string `json:"account_email,omitempty"`
	Product         string `json:"product,omitempty"`
	Plan            string `json:"plan,omitempty"`
	PlanID          string `json:"plan_id,omitempty"`
	BillingRequired bool   `json:"billing_required,omitempty"`
}

// CDKRequiredAction describes a follow-up action without exposing any upstream URL.
type CDKRequiredAction struct {
	Type      string  `json:"type"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

// SanitizedRedemption is the white-label redemption order representation.
type SanitizedRedemption struct {
	ID               string             `json:"id"`
	Status           string             `json:"status"`
	AccountEmail     string             `json:"account_email,omitempty"`
	Product          string             `json:"product,omitempty"`
	Plan             string             `json:"plan,omitempty"`
	PlanID           string             `json:"plan_id,omitempty"`
	ClientRequestID  string             `json:"client_request_id,omitempty"`
	CanResubmit      bool               `json:"can_resubmit"`
	CanUpdateSession bool               `json:"can_update_session"`
	RequiredAction   *CDKRequiredAction `json:"required_action,omitempty"`
	ResultErrorCode  string             `json:"result_error_code,omitempty"`
	CreatedAt        *string            `json:"created_at,omitempty"`
	UpdatedAt        *string            `json:"updated_at,omitempty"`
	Version          int64              `json:"version,omitempty"`
}

// CDKSubmitRedemptionResult is returned by POST /redemptions.
type CDKSubmitRedemptionResult struct {
	Order      *SanitizedRedemption `json:"order"`
	OrderToken string               `json:"order_token"`
}

// CDKRedemptionEnvelope wraps a single sanitized order under "order".
type CDKRedemptionEnvelope struct {
	Order *SanitizedRedemption `json:"order"`
}

// SanitizedInvoice contains only non-vendor scalar invoice fields.
type SanitizedInvoice struct {
	ID            string  `json:"id,omitempty"`
	OrderID       string  `json:"order_id,omitempty"`
	InvoiceNumber string  `json:"invoice_number,omitempty"`
	Status        string  `json:"status,omitempty"`
	AccountEmail  string  `json:"account_email,omitempty"`
	Product       string  `json:"product,omitempty"`
	Plan          string  `json:"plan,omitempty"`
	BillingName   string  `json:"billing_name,omitempty"`
	IssuedAt      *string `json:"issued_at,omitempty"`
	CreatedAt     *string `json:"created_at,omitempty"`
}

// CDKInvoiceEnvelope wraps a single sanitized invoice under "invoice".
type CDKInvoiceEnvelope struct {
	Invoice *SanitizedInvoice `json:"invoice"`
}

// SanitizedVerificationSession contains Stripe Elements client credentials.
type SanitizedVerificationSession struct {
	Provider       string  `json:"provider"`
	PublishableKey string  `json:"publishable_key"`
	ClientSecret   string  `json:"client_secret"`
	ExpiresAt      *string `json:"expires_at,omitempty"`
}

// CDKVerificationCode represents the optional arriving verification code.
type CDKVerificationCode struct {
	Available bool    `json:"available"`
	Code      string  `json:"code,omitempty"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

// SanitizedCodeLookup represents a single white-label code lookup result.
type SanitizedCodeLookup struct {
	CDKCode          string               `json:"cdk_code"`
	Status           string               `json:"status"`
	Used             bool                 `json:"used"`
	UsedAt           *string              `json:"used_at,omitempty"`
	Product          string               `json:"product,omitempty"`
	Plan             string               `json:"plan,omitempty"`
	PlanID           string               `json:"plan_id,omitempty"`
	AccountEmail     string               `json:"account_email,omitempty"`
	CanResubmit      bool                 `json:"can_resubmit"`
	CanUpdateSession bool                 `json:"can_update_session"`
	Order            *SanitizedRedemption `json:"order,omitempty"`
}

// CDKCodeQueryResult is returned by POST /code-queries.
type CDKCodeQueryResult struct {
	Lookup     *SanitizedCodeLookup `json:"lookup"`
	OrderToken string               `json:"order_token,omitempty"`
}

// SanitizedBatchCodeResult represents one entry in batch code lookup results.
type SanitizedBatchCodeResult struct {
	CDKCode      string  `json:"cdk_code"`
	Status       string  `json:"status"`
	Used         *bool   `json:"used,omitempty"`
	UsedAt       *string `json:"used_at,omitempty"`
	Product      string  `json:"product,omitempty"`
	Plan         string  `json:"plan,omitempty"`
	PlanID       string  `json:"plan_id,omitempty"`
	AccountEmail string  `json:"account_email,omitempty"`
	MessageCode  string  `json:"message_code,omitempty"`
}

// SanitizedBatchCodeLookup represents the response of POST /code-batch-queries.
type SanitizedBatchCodeLookup struct {
	Total   int                        `json:"total"`
	Max     int                        `json:"max"`
	Results []SanitizedBatchCodeResult `json:"results"`
}

// SanitizedDiscountEligibility represents discount eligibility without pricing.
type SanitizedDiscountEligibility struct {
	Eligible   bool   `json:"eligible"`
	PercentOff int    `json:"percent_off"`
	Reason     string `json:"reason"`
}

// SanitizedUpgradePlan represents an upgrade option without pricing.
type SanitizedUpgradePlan struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
}

// SanitizedUpgradeEligibility represents upgrade eligibility without pricing.
type SanitizedUpgradeEligibility struct {
	Eligible bool                   `json:"eligible"`
	Reason   string                 `json:"reason"`
	Plans    []SanitizedUpgradePlan `json:"plans"`
}

// SanitizedAccountCheck represents POST /account-checks response without quotes.
type SanitizedAccountCheck struct {
	AccountEmail          string                       `json:"account_email"`
	AccountStatus         string                       `json:"account_status"`
	CurrentPlan           string                       `json:"current_plan"`
	Plus50PercentDiscount SanitizedDiscountEligibility `json:"plus_50_percent_discount"`
	Upgrade               SanitizedUpgradeEligibility  `json:"upgrade"`
}

// SubmitCDKRedemptionInput represents the validated submission input.
type SubmitCDKRedemptionInput struct {
	PreflightToken  string               `json:"preflight_token"`
	ClientRequestID string               `json:"client_request_id"`
	BillingName     string               `json:"billing_name,omitempty"`
	BillingAddress  *cdki.BillingAddress `json:"billing_address,omitempty"`
}

// CDKRedeemAdminConfig is the masked admin configuration view.
type CDKRedeemAdminConfig struct {
	Enabled          bool   `json:"enabled"`
	APIBaseURL       string `json:"api_base_url"`
	APIKeyConfigured bool   `json:"api_key_configured"`
	APIKeyMasked     string `json:"api_key_masked"`
}

// UpdateCDKRedeemAdminConfigInput is the admin configuration update payload.
type UpdateCDKRedeemAdminConfigInput struct {
	Enabled     bool   `json:"enabled"`
	APIBaseURL  string `json:"api_base_url"`
	APIKey      string `json:"api_key"`
	ClearAPIKey bool   `json:"clear_api_key"`
}

// TestCDKRedeemConnectionInput optionally overrides stored settings for connection testing.
type TestCDKRedeemConnectionInput struct {
	APIBaseURL string `json:"api_base_url"`
	APIKey     string `json:"api_key"`
}

// CDKRedeemTestResult summarizes upstream GET /application verification.
type CDKRedeemTestResult struct {
	OK          bool     `json:"ok"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Scopes      []string `json:"scopes"`
	RPM         int      `json:"rpm"`
	IPAllowlist []string `json:"ip_allowlist"`
	ExpiresAt   *string  `json:"expires_at,omitempty"`
}

// SignOrderToken generates a stateless 24-hour HMAC capability token bound to orderID.
func (s *CDKRedeemService) SignOrderToken(orderID string, now time.Time) string {
	orderID = strings.TrimSpace(orderID)
	if s == nil || orderID == "" {
		return ""
	}
	expUnix := strconv.FormatInt(now.Add(cdkOrderTokenTTL).Unix(), 10)
	sig := s.computeOrderMAC(orderID, expUnix)
	return expUnix + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// VerifyOrderToken verifies a capability token in constant time and checks expiry.
func (s *CDKRedeemService) VerifyOrderToken(orderID, token string, now time.Time) bool {
	orderID = strings.TrimSpace(orderID)
	token = strings.TrimSpace(token)
	if s == nil || orderID == "" || token == "" {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	expUnix, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || expUnix <= 0 || now.Unix() >= expUnix {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sig) != sha256.Size {
		return false
	}
	expected := s.computeOrderMAC(orderID, parts[0])
	return hmac.Equal(sig, expected)
}

func (s *CDKRedeemService) computeOrderMAC(orderID, expUnix string) []byte {
	mac := hmac.New(sha256.New, s.hmacKey)
	_, _ = mac.Write([]byte(cdkOrderTokenDomain))
	_, _ = mac.Write([]byte(orderID))
	_, _ = mac.Write([]byte(":"))
	_, _ = mac.Write([]byte(expUnix))
	return mac.Sum(nil)
}

// IsEnabled returns true only when the feature flag is "true" and a decryptable API key exists.
func (s *CDKRedeemService) IsEnabled(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil || s.encryptor == nil {
		return false
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyCDKRedeemEnabled,
		SettingKeyCDKRedeemAPIKeyEncrypted,
	})
	if err != nil || vals[SettingKeyCDKRedeemEnabled] != "true" {
		return false
	}
	encrypted := strings.TrimSpace(vals[SettingKeyCDKRedeemAPIKeyEncrypted])
	if encrypted == "" {
		return false
	}
	plaintext, err := s.encryptor.Decrypt(encrypted)
	return err == nil && strings.TrimSpace(plaintext) != ""
}

// GetAdminConfig returns the masked CDK redemption configuration for admins.
func (s *CDKRedeemService) GetAdminConfig(ctx context.Context) (*CDKRedeemAdminConfig, error) {
	if s == nil || s.settingRepo == nil {
		return &CDKRedeemAdminConfig{
			APIBaseURL: DefaultCDKRedeemAPIBaseURL,
		}, nil
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyCDKRedeemEnabled,
		SettingKeyCDKRedeemAPIBaseURL,
		SettingKeyCDKRedeemAPIKeyEncrypted,
	})
	if err != nil {
		return nil, infraerrors.InternalServer("CDK_CONFIG_READ_FAILED", "failed to load CDK redemption configuration")
	}
	baseURL := strings.TrimSpace(vals[SettingKeyCDKRedeemAPIBaseURL])
	if baseURL == "" {
		baseURL = DefaultCDKRedeemAPIBaseURL
	}
	encrypted := strings.TrimSpace(vals[SettingKeyCDKRedeemAPIKeyEncrypted])
	configured := encrypted != ""
	masked := ""
	if configured && s.encryptor != nil {
		if plain, decErr := s.encryptor.Decrypt(encrypted); decErr == nil && strings.TrimSpace(plain) != "" {
			masked = MaskCDKAPIKey(plain)
		} else {
			configured = false
		}
	}
	return &CDKRedeemAdminConfig{
		Enabled:          vals[SettingKeyCDKRedeemEnabled] == "true",
		APIBaseURL:       baseURL,
		APIKeyConfigured: configured,
		APIKeyMasked:     masked,
	}, nil
}

// UpdateAdminConfig validates and persists the admin configuration and invalidates public settings cache.
func (s *CDKRedeemService) UpdateAdminConfig(ctx context.Context, input UpdateCDKRedeemAdminConfigInput) (*CDKRedeemAdminConfig, error) {
	if s == nil || s.settingRepo == nil {
		return nil, infraerrors.ServiceUnavailable("CDK_CONFIG_UNAVAILABLE", "settings storage is unavailable")
	}
	baseURL, err := cdki.NormalizeBaseURL(input.APIBaseURL, s.allowInsecureLocalForTest)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_API_BASE_URL", "invalid upstream API base URL")
	}

	updates := map[string]string{
		SettingKeyCDKRedeemEnabled:    strconv.FormatBool(input.Enabled),
		SettingKeyCDKRedeemAPIBaseURL: baseURL,
	}

	configured := false
	masked := ""
	newKey := strings.TrimSpace(input.APIKey)

	switch {
	case input.ClearAPIKey:
		updates[SettingKeyCDKRedeemAPIKeyEncrypted] = ""
	case newKey != "":
		if s.encryptor == nil {
			return nil, ErrSecretEncryptionKeyNotConfigured
		}
		encrypted, encErr := s.encryptor.Encrypt(newKey)
		if encErr != nil {
			return nil, infraerrors.InternalServer("CDK_SECRET_ENCRYPT_FAILED", "failed to encrypt API key")
		}
		updates[SettingKeyCDKRedeemAPIKeyEncrypted] = encrypted
		configured = true
		masked = MaskCDKAPIKey(newKey)
	default:
		existing, _ := s.settingRepo.GetValue(ctx, SettingKeyCDKRedeemAPIKeyEncrypted)
		existing = strings.TrimSpace(existing)
		if existing != "" && s.encryptor != nil {
			if plain, decErr := s.encryptor.Decrypt(existing); decErr == nil && strings.TrimSpace(plain) != "" {
				configured = true
				masked = MaskCDKAPIKey(plain)
			}
		}
	}

	if err := s.settingRepo.SetMultiple(ctx, updates); err != nil {
		return nil, infraerrors.InternalServer("CDK_CONFIG_SAVE_FAILED", "failed to save CDK redemption configuration")
	}
	if s.settingService != nil {
		s.settingService.InvalidatePublicSettingsCache()
	}

	return &CDKRedeemAdminConfig{
		Enabled:          input.Enabled,
		APIBaseURL:       baseURL,
		APIKeyConfigured: configured,
		APIKeyMasked:     masked,
	}, nil
}

// TestConnection verifies upstream connectivity via GET /application using override or saved credentials.
func (s *CDKRedeemService) TestConnection(ctx context.Context, input TestCDKRedeemConnectionInput) (*CDKRedeemTestResult, error) {
	if s == nil {
		return nil, ErrCDKRedeemNotConfigured
	}
	rawBaseURL := strings.TrimSpace(input.APIBaseURL)
	apiKey := strings.TrimSpace(input.APIKey)

	if (rawBaseURL == "" || apiKey == "") && s.settingRepo != nil {
		vals, err := s.settingRepo.GetMultiple(ctx, []string{
			SettingKeyCDKRedeemAPIBaseURL,
			SettingKeyCDKRedeemAPIKeyEncrypted,
		})
		if err != nil {
			return nil, infraerrors.InternalServer("CDK_CONFIG_READ_FAILED", "failed to load CDK redemption configuration")
		}
		if rawBaseURL == "" {
			rawBaseURL = strings.TrimSpace(vals[SettingKeyCDKRedeemAPIBaseURL])
		}
		if apiKey == "" {
			encrypted := strings.TrimSpace(vals[SettingKeyCDKRedeemAPIKeyEncrypted])
			if encrypted != "" && s.encryptor != nil {
				plain, decErr := s.encryptor.Decrypt(encrypted)
				if decErr != nil {
					return nil, ErrCDKRedeemNotConfigured
				}
				apiKey = strings.TrimSpace(plain)
			}
		}
	}

	baseURL, err := cdki.NormalizeBaseURL(rawBaseURL, s.allowInsecureLocalForTest)
	if err != nil {
		return nil, infraerrors.BadRequest("INVALID_API_BASE_URL", "invalid upstream API base URL")
	}
	if apiKey == "" {
		return nil, ErrCDKRedeemNotConfigured
	}

	client, err := s.newClient(baseURL, apiKey)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	app, err := client.GetApplication(ctx)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	scopes := app.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	allowlist := app.IPAllowlist
	if allowlist == nil {
		allowlist = []string{}
	}
	return &CDKRedeemTestResult{
		OK:          true,
		Name:        app.Name,
		Enabled:     app.Enabled,
		Scopes:      scopes,
		RPM:         app.RPM,
		IPAllowlist: allowlist,
		ExpiresAt:   app.ExpiresAt,
	}, nil
}

// Preview calls POST /redemptions/previews and strips vendor markers.
func (s *CDKRedeemService) Preview(ctx context.Context, code string) (*CDKPreview, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, infraerrors.BadRequest("INVALID_CODE", "redemption code is required")
	}
	resp, err := client.PreviewRedemption(ctx, code)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &CDKPreview{
		RedemptionToken: resp.RedemptionToken,
		CredentialType:  sanitizeWhiteLabelText(resp.CredentialType),
		Product:         sanitizeWhiteLabelText(resp.Product),
		Plan:            sanitizeWhiteLabelText(resp.Plan),
		PlanID:          sanitizeWhiteLabelText(resp.PlanID),
		Title:           sanitizeWhiteLabelText(resp.Title),
		ExpiresAt:       resp.ExpiresAt,
		RawSummary:      sanitizeRawSummary(resp.RawSummary),
	}, nil
}

// Preflight calls POST /redemptions/preflights and strips upstream quote/cost fields.
func (s *CDKRedeemService) Preflight(ctx context.Context, redemptionToken string, session json.RawMessage) (*CDKPreflight, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	redemptionToken = strings.TrimSpace(redemptionToken)
	if redemptionToken == "" {
		return nil, infraerrors.BadRequest("INVALID_REDEMPTION_TOKEN", "redemption token is required")
	}
	normalizedSession, err := cdki.NormalizeSessionJSON(session)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	resp, err := client.PreflightRedemption(ctx, redemptionToken, normalizedSession)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	status := strings.ToLower(strings.TrimSpace(resp.Status))
	if status != "pricing" && status != "ready" {
		status = "pricing"
	}
	return &CDKPreflight{
		Status:          status,
		RetryAfter:      resp.RetryAfter,
		PreflightToken:  resp.PreflightToken,
		AccountEmail:    resp.AccountEmail,
		Product:         sanitizeWhiteLabelText(resp.Product),
		Plan:            sanitizeWhiteLabelText(resp.Plan),
		PlanID:          sanitizeWhiteLabelText(resp.PlanID),
		BillingRequired: resp.BillingRequired,
	}, nil
}

// SubmitRedemption validates idempotency key and tax-free billing state, submits upstream, and signs an order token.
func (s *CDKRedeemService) SubmitRedemption(ctx context.Context, idempotencyKey string, input SubmitCDKRedemptionInput) (*CDKSubmitRedemptionResult, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	idemKey, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	preflightToken := strings.TrimSpace(input.PreflightToken)
	if preflightToken == "" {
		return nil, infraerrors.BadRequest("INVALID_PREFLIGHT_TOKEN", "preflight token is required")
	}
	clientRequestID := strings.TrimSpace(input.ClientRequestID)
	if clientRequestID == "" {
		return nil, infraerrors.BadRequest("INVALID_CLIENT_REQUEST_ID", "client request id is required")
	}
	var billingAddr *cdki.BillingAddress
	if input.BillingAddress != nil {
		copied := *input.BillingAddress
		copied.State = strings.ToUpper(strings.TrimSpace(copied.State))
		if copied.State != "" {
			if _, ok := allowedCDKBillingStates[copied.State]; !ok {
				return nil, infraerrors.BadRequest("INVALID_BILLING_ADDRESS", "billing state must be one of AK, DE, MT, NH, OR")
			}
		}
		billingAddr = &copied
	}
	order, err := client.SubmitRedemption(ctx, idemKey, cdki.SubmitRedemptionRequest{
		PreflightToken:  preflightToken,
		ClientRequestID: clientRequestID,
		BillingName:     strings.TrimSpace(input.BillingName),
		BillingAddress:  billingAddr,
	})
	if err != nil {
		return nil, mapCDKIError(err)
	}
	sanitized := sanitizeRedemption(order)
	orderToken := ""
	if sanitized != nil && sanitized.ID != "" {
		orderToken = s.SignOrderToken(sanitized.ID, s.now())
	}
	return &CDKSubmitRedemptionResult{
		Order:      sanitized,
		OrderToken: orderToken,
	}, nil
}

// GetRedemption returns the sanitized redemption order after verifying the order capability token.
func (s *CDKRedeemService) GetRedemption(ctx context.Context, id, orderToken string) (*CDKRedemptionEnvelope, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	order, err := client.GetRedemption(ctx, id)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &CDKRedemptionEnvelope{Order: sanitizeRedemption(order)}, nil
}

// RefreshAccountSession updates the order's account session after verifying order token and idempotency key.
func (s *CDKRedeemService) RefreshAccountSession(ctx context.Context, id, orderToken, idempotencyKey string, session json.RawMessage) (*CDKRedemptionEnvelope, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	idemKey, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	normalizedSession, err := cdki.NormalizeSessionJSON(session)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	order, err := client.RefreshAccountSession(ctx, id, idemKey, normalizedSession)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &CDKRedemptionEnvelope{Order: sanitizeRedemption(order)}, nil
}

// CancelRedemption requests cancellation of an order after verifying order token and idempotency key.
func (s *CDKRedeemService) CancelRedemption(ctx context.Context, id, orderToken, idempotencyKey string) (*CDKRedemptionEnvelope, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	idemKey, err := validateIdempotencyKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	order, err := client.CancelRedemption(ctx, id, idemKey)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &CDKRedemptionEnvelope{Order: sanitizeRedemption(order)}, nil
}

// GetInvoice returns whitelisted scalar invoice fields without vendor URLs or pricing.
func (s *CDKRedeemService) GetInvoice(ctx context.Context, id, orderToken string) (*CDKInvoiceEnvelope, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	inv, err := client.GetInvoice(ctx, id)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &CDKInvoiceEnvelope{Invoice: sanitizeInvoice(inv)}, nil
}

// CreateVerificationSession returns Stripe Elements client credentials for 3DS verification.
func (s *CDKRedeemService) CreateVerificationSession(ctx context.Context, id, orderToken string) (*SanitizedVerificationSession, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	vs, err := client.CreateVerificationSession(ctx, id)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &SanitizedVerificationSession{
		Provider:       "stripe",
		PublishableKey: vs.PublishableKey,
		ClientSecret:   vs.ClientSecret,
		ExpiresAt:      vs.ExpiresAt,
	}, nil
}

// GetVerificationCode returns the verification code, mapping upstream 404 to available=false.
func (s *CDKRedeemService) GetVerificationCode(ctx context.Context, id, orderToken string) (*CDKVerificationCode, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	vc, found, err := client.GetVerificationCode(ctx, id)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	if !found || vc == nil {
		return &CDKVerificationCode{Available: false}, nil
	}
	return &CDKVerificationCode{
		Available: true,
		Code:      vc.Code,
		ExpiresAt: vc.ExpiresAt,
	}, nil
}

// SubmitVerificationResult notifies the upstream that verification completed.
func (s *CDKRedeemService) SubmitVerificationResult(ctx context.Context, id, orderToken string) (*CDKRedemptionEnvelope, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireOrderToken(id, orderToken); err != nil {
		return nil, err
	}
	order, err := client.SubmitVerificationResult(ctx, id)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	return &CDKRedemptionEnvelope{Order: sanitizeRedemption(order)}, nil
}

// QueryCode looks up a single code and issues a fresh order token if an order ID is attached.
func (s *CDKRedeemService) QueryCode(ctx context.Context, code string) (*CDKCodeQueryResult, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, infraerrors.BadRequest("INVALID_CODE", "redemption code is required")
	}
	lookup, err := client.QueryCode(ctx, code)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	sanitizedOrder := sanitizeRedemption(lookup.Order)
	orderToken := ""
	if sanitizedOrder != nil && sanitizedOrder.ID != "" {
		orderToken = s.SignOrderToken(sanitizedOrder.ID, s.now())
	}
	return &CDKCodeQueryResult{
		Lookup: &SanitizedCodeLookup{
			CDKCode:          lookup.CDKCode,
			Status:           sanitizeWhiteLabelText(lookup.Status),
			Used:             lookup.Used,
			UsedAt:           lookup.UsedAt,
			Product:          sanitizeWhiteLabelText(lookup.Product),
			Plan:             sanitizeWhiteLabelText(lookup.Plan),
			PlanID:           sanitizeWhiteLabelText(lookup.PlanID),
			AccountEmail:     lookup.AccountEmail,
			CanResubmit:      lookup.CanResubmit,
			CanUpdateSession: lookup.CanUpdateSession,
			Order:            sanitizedOrder,
		},
		OrderToken: orderToken,
	}, nil
}

// BatchQueryCodes looks up 1..100 codes and strips raw upstream messages.
func (s *CDKRedeemService) BatchQueryCodes(ctx context.Context, codes []string) (*SanitizedBatchCodeLookup, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	if len(codes) == 0 || len(codes) > cdki.MaxBatchQueryCodes {
		return nil, infraerrors.BadRequest("INVALID_BATCH_SIZE", "batch query must contain between 1 and 100 codes")
	}
	resp, err := client.BatchQueryCodes(ctx, codes)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	results := make([]SanitizedBatchCodeResult, 0, len(resp.Results))
	for _, item := range resp.Results {
		msgCode := firstNonEmpty(
			sanitizeErrorCode(item.MessageCode),
			sanitizeErrorCode(item.ErrorCode),
			sanitizeErrorCode(item.Code),
			sanitizeErrorCode(item.Message),
		)
		results = append(results, SanitizedBatchCodeResult{
			CDKCode:      item.CDKCode,
			Status:       sanitizeWhiteLabelText(item.Status),
			Used:         item.Used,
			UsedAt:       item.UsedAt,
			Product:      sanitizeWhiteLabelText(item.Product),
			Plan:         sanitizeWhiteLabelText(item.Plan),
			PlanID:       sanitizeWhiteLabelText(item.PlanID),
			AccountEmail: item.AccountEmail,
			MessageCode:  msgCode,
		})
	}
	maxVal := resp.Max
	if maxVal <= 0 {
		maxVal = cdki.MaxBatchQueryCodes
	}
	return &SanitizedBatchCodeLookup{
		Total:   resp.Total,
		Max:     maxVal,
		Results: results,
	}, nil
}

// CheckAccount checks account eligibility and strips all quote/quotes pricing fields.
func (s *CDKRedeemService) CheckAccount(ctx context.Context, session json.RawMessage) (*SanitizedAccountCheck, error) {
	client, err := s.activeClient(ctx)
	if err != nil {
		return nil, err
	}
	normalizedSession, err := cdki.NormalizeSessionJSON(session)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	resp, err := client.CheckAccount(ctx, normalizedSession)
	if err != nil {
		return nil, mapCDKIError(err)
	}
	plans := make([]SanitizedUpgradePlan, 0, len(resp.Upgrade.Plans))
	for _, p := range resp.Upgrade.Plans {
		plans = append(plans, SanitizedUpgradePlan{
			ID:       sanitizeWhiteLabelText(p.ID),
			Label:    sanitizeWhiteLabelText(p.Label),
			Eligible: p.Eligible,
			Reason:   sanitizeWhiteLabelText(p.Reason),
		})
	}
	return &SanitizedAccountCheck{
		AccountEmail:  resp.AccountEmail,
		AccountStatus: sanitizeWhiteLabelText(resp.AccountStatus),
		CurrentPlan:   sanitizeWhiteLabelText(resp.CurrentPlan),
		Plus50PercentDiscount: SanitizedDiscountEligibility{
			Eligible:   resp.Plus50PercentDiscount.Eligible,
			PercentOff: resp.Plus50PercentDiscount.PercentOff,
			Reason:     sanitizeWhiteLabelText(resp.Plus50PercentDiscount.Reason),
		},
		Upgrade: SanitizedUpgradeEligibility{
			Eligible: resp.Upgrade.Eligible,
			Reason:   sanitizeWhiteLabelText(resp.Upgrade.Reason),
			Plans:    plans,
		},
	}, nil
}

func (s *CDKRedeemService) now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *CDKRedeemService) requireOrderToken(orderID, token string) error {
	if !s.VerifyOrderToken(orderID, token, s.now()) {
		return ErrCDKOrderTokenInvalid
	}
	return nil
}

func (s *CDKRedeemService) activeClient(ctx context.Context) (*cdki.Client, error) {
	if s == nil || s.settingRepo == nil {
		return nil, ErrCDKRedeemDisabled
	}
	vals, err := s.settingRepo.GetMultiple(ctx, []string{
		SettingKeyCDKRedeemEnabled,
		SettingKeyCDKRedeemAPIBaseURL,
		SettingKeyCDKRedeemAPIKeyEncrypted,
	})
	if err != nil || vals[SettingKeyCDKRedeemEnabled] != "true" {
		return nil, ErrCDKRedeemDisabled
	}
	encrypted := strings.TrimSpace(vals[SettingKeyCDKRedeemAPIKeyEncrypted])
	if encrypted == "" || s.encryptor == nil {
		return nil, ErrCDKRedeemNotConfigured
	}
	apiKey, err := s.encryptor.Decrypt(encrypted)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return nil, ErrCDKRedeemNotConfigured
	}
	baseURL := strings.TrimSpace(vals[SettingKeyCDKRedeemAPIBaseURL])
	client, err := s.newClient(baseURL, apiKey)
	if err != nil {
		return nil, ErrCDKRedeemNotConfigured
	}
	return client, nil
}

func (s *CDKRedeemService) newClient(baseURL, apiKey string) (*cdki.Client, error) {
	var opts []cdki.Option
	if s.allowInsecureLocalForTest {
		opts = append(opts, cdki.WithAllowInsecureLocalForTest())
	}
	if s.httpClientForTest != nil {
		opts = append(opts, cdki.WithHTTPClient(s.httpClientForTest))
	}
	return cdki.NewClient(baseURL, apiKey, opts...)
}

func validateIdempotencyKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if len(key) < cdkMinIdemKeyLen || len(key) > cdkMaxIdemKeyLen {
		return "", infraerrors.BadRequest("INVALID_IDEMPOTENCY_KEY", "Idempotency-Key length must be between 8 and 128 characters")
	}
	return key, nil
}

// MaskCDKAPIKey returns a masked representation of an API key (e.g. cdk_****1234).
func MaskCDKAPIKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return "****"
	}
	if len(key) <= 8 {
		return key[:2] + "****" + key[len(key)-2:]
	}
	return key[:4] + "****" + key[len(key)-4:]
}

func sanitizeRedemption(r *cdki.Redemption) *SanitizedRedemption {
	if r == nil {
		return nil
	}
	var action *CDKRequiredAction
	srcAction := r.RequiredAction
	if srcAction == nil {
		srcAction = r.RequiresAction
	}
	if srcAction != nil && strings.TrimSpace(srcAction.Type) != "" {
		action = &CDKRequiredAction{
			Type:      sanitizeWhiteLabelText(srcAction.Type),
			ExpiresAt: srcAction.ExpiresAt,
		}
	}
	resultErrCode := sanitizeErrorCode(r.ResultErrorCode)
	if resultErrCode == "" && r.Result != nil {
		resultErrCode = firstNonEmpty(sanitizeErrorCode(r.Result.ErrorCode), sanitizeErrorCode(r.Result.Code))
	}
	return &SanitizedRedemption{
		ID:               r.ID,
		Status:           sanitizeWhiteLabelText(r.Status),
		AccountEmail:     r.AccountEmail,
		Product:          sanitizeWhiteLabelText(r.Product),
		Plan:             sanitizeWhiteLabelText(r.Plan),
		PlanID:           sanitizeWhiteLabelText(r.PlanID),
		ClientRequestID:  r.ClientRequestID,
		CanResubmit:      r.CanResubmit,
		CanUpdateSession: r.CanUpdateSession,
		RequiredAction:   action,
		ResultErrorCode:  resultErrCode,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
		Version:          r.Version,
	}
}

func sanitizeInvoice(inv *cdki.Invoice) *SanitizedInvoice {
	if inv == nil {
		return nil
	}
	return &SanitizedInvoice{
		ID:            inv.ID,
		OrderID:       inv.OrderID,
		InvoiceNumber: sanitizeWhiteLabelText(inv.InvoiceNumber),
		Status:        sanitizeWhiteLabelText(inv.Status),
		AccountEmail:  inv.AccountEmail,
		Product:       sanitizeWhiteLabelText(inv.Product),
		Plan:          sanitizeWhiteLabelText(inv.Plan),
		BillingName:   sanitizeWhiteLabelText(inv.BillingName),
		IssuedAt:      inv.IssuedAt,
		CreatedAt:     inv.CreatedAt,
	}
}

func sanitizeWhiteLabelText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = reCDKVendorURL.ReplaceAllString(s, "")
	s = reCDKVendorTerms.ReplaceAllString(s, "")
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func sanitizeErrorCode(raw string) string {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if code == "" || !reCDKEnumCode.MatchString(code) {
		return ""
	}
	if strings.Contains(code, "CDKI") || strings.Contains(code, "AICDK") || strings.Contains(code, "GETCODEX") {
		return ""
	}
	return code
}

func isForbiddenSummaryKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, needle := range []string{
		"url", "link", "quote", "price", "amount", "cost", "fee",
		"payment", "request_id", "provider", "vendor", "supplier",
		"cdki", "aicdk", "getcodex",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func sanitizeRawSummary(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return ""
		}
		return sanitizeWhiteLabelText(s)
	case '{':
		var m map[string]any
		if err := json.Unmarshal(trimmed, &m); err != nil {
			return ""
		}
		entries := formatSummaryObject(m, "")
		return strings.Join(entries, "; ")
	default:
		return ""
	}
}

func formatSummaryObject(m map[string]any, prefix string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if !isForbiddenSummaryKey(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var entries []string
	for _, k := range keys {
		label := k
		if prefix != "" {
			label = prefix + "." + k
		}
		switch val := m[k].(type) {
		case string:
			if s := sanitizeWhiteLabelText(val); s != "" {
				entries = append(entries, label+": "+s)
			}
		case bool:
			entries = append(entries, label+": "+strconv.FormatBool(val))
		case float64:
			entries = append(entries, label+": "+strconv.FormatFloat(val, 'f', -1, 64))
		case map[string]any:
			entries = append(entries, formatSummaryObject(val, label)...)
		case []any:
			if items := formatSummarySlice(val); len(items) > 0 {
				entries = append(entries, label+": "+strings.Join(items, ", "))
			}
		}
	}
	return entries
}

func formatSummarySlice(items []any) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		switch val := item.(type) {
		case string:
			if s := sanitizeWhiteLabelText(val); s != "" {
				out = append(out, s)
			}
		case bool:
			out = append(out, strconv.FormatBool(val))
		case float64:
			out = append(out, strconv.FormatFloat(val, 'f', -1, 64))
		case map[string]any:
			if sub := formatSummaryObject(val, ""); len(sub) > 0 {
				out = append(out, strings.Join(sub, ", "))
			}
		}
	}
	return out
}

func mapCDKIError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, cdki.ErrInvalidSession):
		return infraerrors.BadRequest("SESSION_TOKEN_INVALID", "account session must be a valid JSON object")
	case errors.Is(err, cdki.ErrInvalidOrderID):
		return infraerrors.BadRequest("INVALID_ORDER_ID", "invalid order identifier")
	case errors.Is(err, cdki.ErrInvalidBatchSize):
		return infraerrors.BadRequest("INVALID_BATCH_SIZE", "batch query must contain between 1 and 100 codes")
	case errors.Is(err, cdki.ErrEmptyCode):
		return infraerrors.BadRequest("INVALID_CODE", "redemption code is required")
	case errors.Is(err, context.DeadlineExceeded):
		return infraerrors.GatewayTimeout("CDK_UPSTREAM_TIMEOUT", "redemption service timed out, please try again")
	}

	apiErr, ok := cdki.AsAPIError(err)
	if !ok {
		return ErrCDKUpstreamUnavailable
	}

	code := sanitizeErrorCode(apiErr.Code)
	meta := map[string]string{}
	if apiErr.RetryAfter > 0 {
		meta["retry_after"] = strconv.Itoa(apiErr.RetryAfter)
	}
	if apiErr.Uncertain || code == "OUTCOME_UNKNOWN" {
		meta["uncertain"] = "true"
	}

	var appErr *infraerrors.ApplicationError

	// Never propagate HTTP 401 or upstream auth/IP/scope rejections to callers.
	switch apiErr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		appErr = ErrCDKUpstreamUnavailable
	default:
		switch code {
		case "UNAUTHORIZED", "FORBIDDEN", "INVALID_API_KEY", "API_KEY_EXPIRED",
			"API_KEY_DISABLED", "IP_NOT_ALLOWED", "INSUFFICIENT_SCOPE", "SCOPE_DENIED":
			appErr = ErrCDKUpstreamUnavailable
		case "CDK_LOCKED":
			appErr = infraerrors.Conflict("CDK_LOCKED", "this code is currently locked by another request")
		case "INVALID_CODE":
			appErr = infraerrors.BadRequest("INVALID_CODE", "invalid redemption code")
		case "CODE_NOT_FOUND":
			appErr = infraerrors.NotFound("CODE_NOT_FOUND", "redemption code not found")
		case "CODE_ALREADY_USED":
			appErr = infraerrors.Conflict("CODE_ALREADY_USED", "this redemption code has already been used")
		case "CODE_EXPIRED":
			appErr = infraerrors.New(http.StatusGone, "CODE_EXPIRED", "this redemption code has expired")
		case "SESSION_TOKEN_EXPIRED":
			appErr = infraerrors.New(http.StatusUnprocessableEntity, "SESSION_TOKEN_EXPIRED", "account session has expired, please sign in again")
		case "SESSION_TOKEN_INVALID", "INVALID_SESSION":
			appErr = infraerrors.BadRequest("SESSION_TOKEN_INVALID", "invalid account session")
		case "INVALID_BILLING_NAME":
			appErr = infraerrors.BadRequest("INVALID_BILLING_NAME", "invalid billing name")
		case "INVALID_BILLING_ADDRESS":
			appErr = infraerrors.BadRequest("INVALID_BILLING_ADDRESS", "invalid billing address")
		case "ACCOUNT_COOLDOWN":
			appErr = infraerrors.New(http.StatusUnprocessableEntity, "ACCOUNT_COOLDOWN", "account is temporarily in cooldown, please retry later")
		case "VERIFICATION_UNAVAILABLE":
			appErr = infraerrors.Conflict("VERIFICATION_UNAVAILABLE", "verification is not currently available for this order")
		case "VERIFICATION_NOT_COMPLETED":
			appErr = infraerrors.New(http.StatusUnprocessableEntity, "VERIFICATION_NOT_COMPLETED", "verification has not been completed yet")
		case "IDEMPOTENCY_CONFLICT":
			appErr = infraerrors.Conflict("IDEMPOTENCY_CONFLICT", "idempotency key conflict, please retry with a new key")
		case "OUTCOME_UNKNOWN":
			appErr = infraerrors.ServiceUnavailable("OUTCOME_UNKNOWN", "request outcome is uncertain, please check order status before retrying")
		case "RATE_LIMITED", "TOO_MANY_REQUESTS":
			appErr = infraerrors.TooManyRequests("RATE_LIMITED", "too many requests, please retry later")
		case "REDEMPTION_NOT_FOUND", "ORDER_NOT_FOUND":
			appErr = infraerrors.NotFound(code, "order not found")
		case "INVOICE_NOT_FOUND":
			appErr = infraerrors.NotFound("INVOICE_NOT_FOUND", "invoice is not available yet")
		case "INVALID_REDEMPTION_TOKEN":
			appErr = infraerrors.BadRequest("INVALID_REDEMPTION_TOKEN", "invalid or expired redemption token")
		case "INVALID_PREFLIGHT_TOKEN":
			appErr = infraerrors.BadRequest("INVALID_PREFLIGHT_TOKEN", "invalid or expired preflight token")
		case "INVALID_IDEMPOTENCY_KEY":
			appErr = infraerrors.BadRequest("INVALID_IDEMPOTENCY_KEY", "invalid idempotency key")
		case "REDEMPTION_NOT_CANCELLABLE":
			appErr = infraerrors.Conflict("REDEMPTION_NOT_CANCELLABLE", "order cannot be cancelled in its current state")
		default:
			switch apiErr.StatusCode {
			case http.StatusBadRequest:
				appErr = infraerrors.BadRequest(firstNonEmpty(code, "BAD_REQUEST"), "invalid request")
			case http.StatusNotFound:
				appErr = infraerrors.NotFound(firstNonEmpty(code, "NOT_FOUND"), "resource not found")
			case http.StatusConflict:
				appErr = infraerrors.Conflict(firstNonEmpty(code, "CONFLICT"), "request conflicts with current resource state")
			case http.StatusGone:
				appErr = infraerrors.New(http.StatusGone, firstNonEmpty(code, "GONE"), "resource is no longer available")
			case http.StatusUnprocessableEntity:
				appErr = infraerrors.New(http.StatusUnprocessableEntity, firstNonEmpty(code, "UNPROCESSABLE_ENTITY"), "request could not be processed")
			case http.StatusTooManyRequests:
				appErr = infraerrors.TooManyRequests("RATE_LIMITED", "too many requests, please retry later")
			case http.StatusGatewayTimeout:
				appErr = infraerrors.GatewayTimeout("CDK_UPSTREAM_TIMEOUT", "redemption service timed out, please try again")
			default:
				appErr = ErrCDKUpstreamUnavailable
			}
		}
	}

	if len(meta) > 0 {
		return appErr.WithMetadata(meta)
	}
	return appErr
}
