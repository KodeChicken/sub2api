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
	allowInsecureLocalForTest bool
	httpClientForTest         *http.Client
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
