package admin

import (
	"errors"
	"io"
	"net/http"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// CDKRedeemHandler handles admin configuration and connectivity tests for CDK redemption.
type CDKRedeemHandler struct {
	service *service.CDKRedeemService
}

// NewCDKRedeemHandler creates a new admin CDKRedeemHandler.
func NewCDKRedeemHandler(svc *service.CDKRedeemService) *CDKRedeemHandler {
	return &CDKRedeemHandler{service: svc}
}

// GetConfig handles GET /api/v1/admin/cdk-redeem/config.
func (h *CDKRedeemHandler) GetConfig(c *gin.Context) {
	cfg, err := h.service.GetAdminConfig(c.Request.Context())
	if err != nil {
		writeAdminCDKError(c, err)
		return
	}
	response.Success(c, cfg)
}

// UpdateConfig handles PUT /api/v1/admin/cdk-redeem/config.
func (h *CDKRedeemHandler) UpdateConfig(c *gin.Context) {
	var req service.UpdateCDKRedeemAdminConfigInput
	if err := c.ShouldBindJSON(&req); err != nil {
		writeAdminCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	cfg, err := h.service.UpdateAdminConfig(c.Request.Context(), req)
	if err != nil {
		writeAdminCDKError(c, err)
		return
	}
	response.Success(c, cfg)
}

// TestConnection handles POST /api/v1/admin/cdk-redeem/test.
func (h *CDKRedeemHandler) TestConnection(c *gin.Context) {
	var req service.TestCDKRedeemConnectionInput
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		writeAdminCDKError(c, infraerrors.BadRequest("INVALID_REQUEST", "invalid request body"))
		return
	}
	res, err := h.service.TestConnection(c.Request.Context(), req)
	if err != nil {
		writeAdminCDKError(c, err)
		return
	}
	response.Success(c, res)
}

func writeAdminCDKError(c *gin.Context, err error) {
	statusCode, status := infraerrors.ToHTTP(err)
	// Never return HTTP 401 from upstream test failures to avoid forcing admin logout.
	if statusCode == http.StatusUnauthorized {
		statusCode = http.StatusServiceUnavailable
		status.Reason = "CDK_UPSTREAM_UNAVAILABLE"
		status.Message = "redemption service is temporarily unavailable"
	}
	response.ErrorWithDetails(c, statusCode, status.Message, status.Reason, status.Metadata)
}
