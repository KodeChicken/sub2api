package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	cdkOrderTokenHeader    = "X-CDK-Order-Token"
	cdkIdempotencyKeyHdr   = "Idempotency-Key"
)

// CDKRedeemHandler serves the public stateless white-label CDK redemption endpoints.
type CDKRedeemHandler struct {
	service *service.CDKRedeemService
}

// NewCDKRedeemHandler creates a new public CDKRedeemHandler.
func NewCDKRedeemHandler(svc *service.CDKRedeemService) *CDKRedeemHandler {
	return &CDKRedeemHandler{service: svc}
}

type cdkPreviewRequest struct {
	Code string `json:"code"`
}

type cdkPreflightRequest struct {
	RedemptionToken string          `json:"redemption_token"`
	Session         json.RawMessage `json:"session"`
}

type cdkSessionRequest struct {
	Session json.RawMessage `json:"session"`
}

type cdkInvoiceDownloadRequest struct {
	Session   json.RawMessage `json:"session"`
	InvoiceID string          `json:"invoice_id"`
}

type cdkCodeQueryRequest struct {
	Code string `json:"code"`
}

type cdkBatchCodeQueryRequest struct {
	Codes []string `json:"codes"`
}

// Preview handles POST /api/v1/cdk-redeem/previews.
func (h *CDKRedeemHandler) Preview(c *gin.Context) {
	var req cdkPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.Preview(c.Request.Context(), req.Code)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// Preflight handles POST /api/v1/cdk-redeem/preflights.
func (h *CDKRedeemHandler) Preflight(c *gin.Context) {
	var req cdkPreflightRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.Preflight(c.Request.Context(), req.RedemptionToken, req.Session)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	if res != nil && res.RetryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(res.RetryAfter))
	}
	response.Success(c, res)
}

// SubmitRedemption handles POST /api/v1/cdk-redeem/redemptions (202 Accepted).
func (h *CDKRedeemHandler) SubmitRedemption(c *gin.Context) {
	var req service.SubmitCDKRedemptionInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.SubmitRedemption(c.Request.Context(), extractIdempotencyKey(c), req)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Accepted(c, res)
}

// GetRedemption handles GET /api/v1/cdk-redeem/redemptions/:id.
func (h *CDKRedeemHandler) GetRedemption(c *gin.Context) {
	res, err := h.service.GetRedemption(c.Request.Context(), c.Param("id"), extractOrderToken(c))
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// RefreshAccountSession handles PUT /api/v1/cdk-redeem/redemptions/:id/account-session.
func (h *CDKRedeemHandler) RefreshAccountSession(c *gin.Context) {
	var req cdkSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.RefreshAccountSession(
		c.Request.Context(),
		c.Param("id"),
		extractOrderToken(c),
		extractIdempotencyKey(c),
		req.Session,
	)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// CancelRedemption handles POST /api/v1/cdk-redeem/redemptions/:id/cancellations (202 Accepted).
func (h *CDKRedeemHandler) CancelRedemption(c *gin.Context) {
	res, err := h.service.CancelRedemption(
		c.Request.Context(),
		c.Param("id"),
		extractOrderToken(c),
		extractIdempotencyKey(c),
	)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Accepted(c, res)
}

// GetInvoice handles GET /api/v1/cdk-redeem/redemptions/:id/invoice.
func (h *CDKRedeemHandler) GetInvoice(c *gin.Context) {
	res, err := h.service.GetInvoice(c.Request.Context(), c.Param("id"), extractOrderToken(c))
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// CreateVerificationSession handles POST /api/v1/cdk-redeem/redemptions/:id/verification-sessions.
func (h *CDKRedeemHandler) CreateVerificationSession(c *gin.Context) {
	res, err := h.service.CreateVerificationSession(c.Request.Context(), c.Param("id"), extractOrderToken(c))
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// GetVerificationCode handles GET /api/v1/cdk-redeem/redemptions/:id/verification-code.
func (h *CDKRedeemHandler) GetVerificationCode(c *gin.Context) {
	res, err := h.service.GetVerificationCode(c.Request.Context(), c.Param("id"), extractOrderToken(c))
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// SubmitVerificationResult handles POST /api/v1/cdk-redeem/redemptions/:id/verification-results.
func (h *CDKRedeemHandler) SubmitVerificationResult(c *gin.Context) {
	res, err := h.service.SubmitVerificationResult(c.Request.Context(), c.Param("id"), extractOrderToken(c))
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// QueryCode handles POST /api/v1/cdk-redeem/code-queries.
func (h *CDKRedeemHandler) QueryCode(c *gin.Context) {
	var req cdkCodeQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.QueryCode(c.Request.Context(), req.Code)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// BatchQueryCodes handles POST /api/v1/cdk-redeem/code-batch-queries.
func (h *CDKRedeemHandler) BatchQueryCodes(c *gin.Context) {
	var req cdkBatchCodeQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.BatchQueryCodes(c.Request.Context(), req.Codes)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// CheckAccount handles POST /api/v1/cdk-redeem/account-checks.
func (h *CDKRedeemHandler) CheckAccount(c *gin.Context) {
	var req cdkSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.CheckAccount(c.Request.Context(), req.Session)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// ListAccountInvoices handles POST /api/v1/cdk-redeem/account-invoices.
func (h *CDKRedeemHandler) ListAccountInvoices(c *gin.Context) {
	var req cdkSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.ListAccountInvoices(c.Request.Context(), req.Session)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	response.Success(c, res)
}

// DownloadAccountInvoice handles POST /api/v1/cdk-redeem/account-invoices/download.
// Streams the official Stripe Invoice PDF directly from memory without storing it on disk.
func (h *CDKRedeemHandler) DownloadAccountInvoice(c *gin.Context) {
	var req cdkInvoiceDownloadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.DownloadAccountInvoicePDF(c.Request.Context(), req.Session, req.InvoiceID)
	if err != nil {
		writeCDKError(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+res.Filename+`"`)
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private")
	c.Header("Pragma", "no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Length", strconv.Itoa(len(res.Data)))
	c.Data(http.StatusOK, "application/pdf", res.Data)
}

func extractOrderToken(c *gin.Context) string {
	return strings.TrimSpace(c.GetHeader(cdkOrderTokenHeader))
}

func extractIdempotencyKey(c *gin.Context) string {
	return strings.TrimSpace(c.GetHeader(cdkIdempotencyKeyHdr))
}

func writeCDKError(c *gin.Context, err error) {
	statusCode, status := infraerrors.ToHTTP(err)
	// Defense-in-depth: public CDK endpoints must never return HTTP 401.
	if statusCode == http.StatusUnauthorized {
		statusCode = http.StatusServiceUnavailable
		status.Reason = "CDK_UPSTREAM_UNAVAILABLE"
		status.Message = "redemption service is temporarily unavailable"
	}
	if retryAfter := status.Metadata["retry_after"]; retryAfter != "" {
		c.Header("Retry-After", retryAfter)
	}
	response.ErrorWithDetails(c, statusCode, status.Message, status.Reason, status.Metadata)
}
