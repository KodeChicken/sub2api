package cdki

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the default upstream AICDK Open API 2.0.0 base URL.
	DefaultBaseURL = "https://cdki.link/api/v1"
	// DefaultTimeout is the default HTTP timeout for upstream requests.
	DefaultTimeout = 30 * time.Second
	// MaxBatchQueryCodes is the maximum number of codes allowed per batch query.
	MaxBatchQueryCodes = 100

	maxResponseBytes = 4 << 20
)

// WireError is the upstream error object inside an API envelope.
type WireError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Uncertain bool   `json:"uncertain"`
}

// Envelope is the standard upstream JSON response envelope.
type Envelope[T any] struct {
	OK        bool       `json:"ok"`
	Data      T          `json:"data"`
	Error     *WireError `json:"error"`
	RequestID string     `json:"request_id"`
}

// NormalizeSessionJSON validates that raw is either a JSON object or a JSON-encoded string
// containing a JSON object, and returns its compacted JSON object representation.
// It never echoes payload content in errors.
func NormalizeSessionJSON(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, ErrInvalidSession
	}

	if trimmed[0] == '"' {
		var encoded string
		if err := json.Unmarshal(trimmed, &encoded); err != nil {
			return nil, ErrInvalidSession
		}
		trimmed = bytes.TrimSpace([]byte(encoded))
		if len(trimmed) == 0 {
			return nil, ErrInvalidSession
		}
	}

	if trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return nil, ErrInvalidSession
	}

	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return nil, ErrInvalidSession
	}

	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return nil, ErrInvalidSession
	}
	return json.RawMessage(compact.Bytes()), nil
}

// ApplicationInfo represents GET /application response data.
type ApplicationInfo struct {
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	Scopes      []string `json:"scopes"`
	RPM         int      `json:"rpm"`
	IPAllowlist []string `json:"ip_allowlist"`
	ExpiresAt   *string  `json:"expires_at,omitempty"`
}

// RedemptionPreview represents POST /redemptions/previews response data.
type RedemptionPreview struct {
	RedemptionToken string         `json:"redemption_token"`
	CredentialType  string         `json:"credential_type"`
	Product         string         `json:"product,omitempty"`
	Plan            string         `json:"plan,omitempty"`
	PlanID          string         `json:"plan_id,omitempty"`
	Title           string         `json:"title,omitempty"`
	ExpiresAt       *string         `json:"expires_at,omitempty"`
	RawSummary      json.RawMessage `json:"raw_summary,omitempty"`
}

// RedemptionPreflight represents POST /redemptions/preflights response data.
type RedemptionPreflight struct {
	Status          string  `json:"status"`
	RetryAfter      int     `json:"retry_after,omitempty"`
	PreflightToken  string  `json:"preflight_token,omitempty"`
	AccountEmail    string  `json:"account_email,omitempty"`
	Product         string  `json:"product,omitempty"`
	Plan            string  `json:"plan,omitempty"`
	PlanID          string  `json:"plan_id,omitempty"`
	BillingRequired bool    `json:"billing_required,omitempty"`
	Quote           any     `json:"quote,omitempty"`
	AmountMinor     *int64  `json:"amount_minor,omitempty"`
	Currency        string  `json:"currency,omitempty"`
}

// BillingAddress represents the optional billing address for redemption submission.
type BillingAddress struct {
	Line1      string `json:"line1,omitempty"`
	Line2      string `json:"line2,omitempty"`
	City       string `json:"city,omitempty"`
	State      string `json:"state,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	Country    string `json:"country,omitempty"`
}

// SubmitRedemptionRequest represents the POST /redemptions request payload.
type SubmitRedemptionRequest struct {
	PreflightToken  string          `json:"preflight_token"`
	ClientRequestID string          `json:"client_request_id"`
	BillingName     string          `json:"billing_name,omitempty"`
	BillingAddress  *BillingAddress `json:"billing_address,omitempty"`
}

// RequiredAction represents an action required on a redemption order.
type RequiredAction struct {
	Type      string  `json:"type"`
	URL       string  `json:"url,omitempty"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

// RedemptionResult represents the result object on a redemption order.
type RedemptionResult struct {
	ErrorCode string `json:"error_code,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
}

// Redemption represents a redemption order returned by upstream endpoints.
type Redemption struct {
	ID               string            `json:"id"`
	Status           string            `json:"status"`
	AccountEmail     string            `json:"account_email,omitempty"`
	Product          string            `json:"product,omitempty"`
	Plan             string            `json:"plan,omitempty"`
	PlanID           string            `json:"plan_id,omitempty"`
	ClientRequestID  string            `json:"client_request_id,omitempty"`
	CanResubmit      bool              `json:"can_resubmit"`
	CanUpdateSession bool              `json:"can_update_session"`
	RequiredAction   *RequiredAction   `json:"required_action,omitempty"`
	RequiresAction   *RequiredAction   `json:"requires_action,omitempty"`
	Result           *RedemptionResult `json:"result,omitempty"`
	ResultErrorCode  string            `json:"result_error_code,omitempty"`
	Quote            any               `json:"quote,omitempty"`
	PaymentIntentID  string            `json:"payment_intent_id,omitempty"`
	PaymentStatus    string            `json:"payment_status,omitempty"`
	CreatedAt        *string           `json:"created_at,omitempty"`
	UpdatedAt        *string           `json:"updated_at,omitempty"`
	Version          int64             `json:"version,omitempty"`
}

// Invoice represents GET /redemptions/{id}/invoice response data.
type Invoice struct {
	ID               string  `json:"id,omitempty"`
	OrderID          string  `json:"order_id,omitempty"`
	InvoiceNumber    string  `json:"invoice_number,omitempty"`
	Status           string  `json:"status,omitempty"`
	AccountEmail     string  `json:"account_email,omitempty"`
	Product          string  `json:"product,omitempty"`
	Plan             string  `json:"plan,omitempty"`
	BillingName      string  `json:"billing_name,omitempty"`
	IssuedAt         *string `json:"issued_at,omitempty"`
	CreatedAt        *string `json:"created_at,omitempty"`
	URL              string  `json:"url,omitempty"`
	HostedInvoiceURL string  `json:"hosted_invoice_url,omitempty"`
	PDFURL           string  `json:"pdf_url,omitempty"`
	Provider         string  `json:"provider,omitempty"`
	Vendor           string  `json:"vendor,omitempty"`
	AmountMinor      *int64  `json:"amount_minor,omitempty"`
	Currency         string  `json:"currency,omitempty"`
}

// VerificationSession represents POST /redemptions/{id}/verification-sessions response data.
type VerificationSession struct {
	Provider       string  `json:"provider,omitempty"`
	PublishableKey string  `json:"publishable_key"`
	ClientSecret   string  `json:"client_secret"`
	ExpiresAt      *string `json:"expires_at,omitempty"`
}

// VerificationCode represents GET /redemptions/{id}/verification-code response data.
type VerificationCode struct {
	Code      string  `json:"code"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

// CodeLookup represents POST /code-queries response data.
type CodeLookup struct {
	CDKCode          string            `json:"cdk_code"`
	Status           string            `json:"status"`
	Used             bool              `json:"used"`
	UsedAt           *string           `json:"used_at,omitempty"`
	Product          string            `json:"product,omitempty"`
	Plan             string            `json:"plan,omitempty"`
	PlanID           string            `json:"plan_id,omitempty"`
	AccountEmail     string            `json:"account_email,omitempty"`
	CanResubmit      bool              `json:"can_resubmit"`
	CanUpdateSession bool              `json:"can_update_session"`
	ID               string            `json:"id,omitempty"`
	ClientRequestID  string            `json:"client_request_id,omitempty"`
	RequiredAction   *RequiredAction   `json:"required_action,omitempty"`
	RequiresAction   *RequiredAction   `json:"requires_action,omitempty"`
	Result           *RedemptionResult `json:"result,omitempty"`
	ResultErrorCode  string            `json:"result_error_code,omitempty"`
	CreatedAt        *string           `json:"created_at,omitempty"`
	UpdatedAt        *string           `json:"updated_at,omitempty"`
	Version          int64             `json:"version,omitempty"`
	Order            *Redemption       `json:"order,omitempty"`
	Redemption       *Redemption       `json:"redemption,omitempty"`
}

// BatchCodeResult represents a single item in POST /code-batch-queries response data.
type BatchCodeResult struct {
	CDKCode      string  `json:"cdk_code"`
	Status       string  `json:"status"`
	Used         *bool   `json:"used,omitempty"`
	UsedAt       *string `json:"used_at,omitempty"`
	Product      string  `json:"product,omitempty"`
	Plan         string  `json:"plan,omitempty"`
	PlanID       string  `json:"plan_id,omitempty"`
	AccountEmail string  `json:"account_email,omitempty"`
	MessageCode  string  `json:"message_code,omitempty"`
	ErrorCode    string  `json:"error_code,omitempty"`
	Code         string  `json:"code,omitempty"`
	Message      string  `json:"message,omitempty"`
}

// BatchCodeLookup represents POST /code-batch-queries response data.
type BatchCodeLookup struct {
	Total   int               `json:"total"`
	Max     int               `json:"max"`
	Results []BatchCodeResult `json:"results"`
}

// DiscountEligibility represents discount eligibility from POST /account-checks.
type DiscountEligibility struct {
	Eligible   bool   `json:"eligible"`
	PercentOff int    `json:"percent_off"`
	Reason     string `json:"reason"`
}

// UpgradePlan represents a plan option from POST /account-checks.
type UpgradePlan struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
	Quote    any    `json:"quote,omitempty"`
	Quotes   any    `json:"quotes,omitempty"`
}

// UpgradeEligibility represents upgrade eligibility from POST /account-checks.
type UpgradeEligibility struct {
	Eligible bool          `json:"eligible"`
	Reason   string        `json:"reason"`
	Plans    []UpgradePlan `json:"plans"`
	Quote    any           `json:"quote,omitempty"`
	Quotes   any           `json:"quotes,omitempty"`
}

// AccountCheckOffers represents nested offer eligibility from POST /account-checks.
type AccountCheckOffers struct {
	Plus50PercentDiscount *DiscountEligibility `json:"plus_50_percent_discount,omitempty"`
}

// AccountCheckSubscription represents nested subscription eligibility from POST /account-checks.
type AccountCheckSubscription struct {
	Offers  *AccountCheckOffers `json:"offers,omitempty"`
	Upgrade *UpgradeEligibility `json:"upgrade,omitempty"`
}

// AccountCheck represents POST /account-checks response data.
type AccountCheck struct {
	AccountEmail          string                    `json:"account_email"`
	AccountStatus         string                    `json:"account_status"`
	CurrentPlan           string                    `json:"current_plan"`
	Plus50PercentDiscount DiscountEligibility       `json:"plus_50_percent_discount"`
	Upgrade               UpgradeEligibility        `json:"upgrade"`
	Subscription          *AccountCheckSubscription `json:"subscription,omitempty"`
	Quote                 any                       `json:"quote,omitempty"`
	Quotes                any                       `json:"quotes,omitempty"`
}

func normalizeOrderID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.Contains(id, "..") || strings.ContainsAny(id, `/\?#`) {
		return "", ErrInvalidOrderID
	}
	for _, r := range id {
		if r <= 0x20 || r == 0x7f {
			return "", ErrInvalidOrderID
		}
	}
	return id, nil
}
