package cdki

import (
	"errors"
	"fmt"
	"net/http"
)

var (
	// ErrInvalidBaseURL indicates the configured upstream base URL failed safety or syntax validation.
	ErrInvalidBaseURL = errors.New("invalid upstream base url")
	// ErrEmptyAPIKey indicates an upstream API key was not provided.
	ErrEmptyAPIKey = errors.New("upstream api key is required")
	// ErrInvalidSession indicates the provided account session payload is not a valid JSON object.
	ErrInvalidSession = errors.New("invalid session json object")
	// ErrInvalidOrderID indicates a redemption order identifier is empty or contains disallowed characters.
	ErrInvalidOrderID = errors.New("invalid order id")
	// ErrInvalidBatchSize indicates batch code query size is outside 1..100.
	ErrInvalidBatchSize = errors.New("batch query size must be between 1 and 100")
	// ErrEmptyCode indicates a redemption code input was empty.
	ErrEmptyCode = errors.New("code is required")
)

// APIError represents an error returned by the upstream API.
// Error() intentionally omits Message, RequestID, and payloads to prevent leaking
// credentials or vendor details into logs and error chains.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	Uncertain  bool
	RequestID  string
	RetryAfter int
}

// Error returns a sanitized summary containing only HTTP status and upstream code.
func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	code := e.Code
	if code == "" {
		code = fmt.Sprintf("HTTP_%d", e.StatusCode)
	}
	return fmt.Sprintf("upstream api error: status=%d code=%s", e.StatusCode, code)
}

// AsAPIError extracts an *APIError from err if present.
func AsAPIError(err error) (*APIError, bool) {
	if err == nil {
		return nil, false
	}
	var target *APIError
	if errors.As(err, &target) && target != nil {
		return target, true
	}
	return nil, false
}

// IsNotFound reports whether err represents an upstream HTTP 404 response.
func IsNotFound(err error) bool {
	apiErr, ok := AsAPIError(err)
	return ok && apiErr.StatusCode == http.StatusNotFound
}
