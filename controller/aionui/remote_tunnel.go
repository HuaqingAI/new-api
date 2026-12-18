package aionui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoaionui "github.com/QuantumNous/new-api/dto/aionui"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	serviceaionui "github.com/QuantumNous/new-api/service/aionui"
	"github.com/gin-gonic/gin"
)

func RemoteTunnelConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	common.ApiSuccess(c, serviceaionui.DefaultRemoteTunnelService().ConfigResponse())
}

func RemoteTunnelCreate(c *gin.Context) { remoteTunnelOperate(c, "create") }
func RemoteTunnelRenew(c *gin.Context)  { remoteTunnelOperate(c, "renew") }
func RemoteTunnelRevoke(c *gin.Context) { remoteTunnelOperate(c, "revoke") }

func remoteTunnelRequest(c *gin.Context) (dtoaionui.RemoteTunnelRequest, error) {
	var request dtoaionui.RemoteTunnelRequest
	if c.ContentType() != "application/json" {
		return request, serviceaionui.ErrRemoteTunnelRequest
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	if err != nil {
		return request, serviceaionui.ErrRemoteTunnelRequest
	}
	var fields map[string]any
	if common.Unmarshal(body, &fields) != nil || len(fields) != 3 {
		return request, serviceaionui.ErrRemoteTunnelRequest
	}
	for key := range fields {
		if key != "environment" && key != "instanceId" && key != "idempotencyKey" {
			return request, serviceaionui.ErrRemoteTunnelRequest
		}
	}
	if common.Unmarshal(body, &request) != nil {
		return request, serviceaionui.ErrRemoteTunnelRequest
	}
	return request, nil
}

func remoteTunnelOperate(c *gin.Context, action string) {
	c.Header("Cache-Control", "no-store")
	request, err := remoteTunnelRequest(c)
	if err != nil {
		remoteTunnelError(c, err)
		return
	}
	actor := serviceaionui.DesktopTokenClaims{UserId: c.GetInt("aionui_user_id"), DeviceId: c.GetString("aionui_device_id")}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	result, err := serviceaionui.DefaultRemoteTunnelService().Operate(ctx, actor, action, c.Param("id"), request, false)
	status := http.StatusOK
	if err != nil {
		status, _ = serviceaionui.RemoteTunnelErrorCode(err)
	}
	actorRole := 0
	var auditActor model.User
	if model.DB.WithContext(ctx).Select("id", "role").First(&auditActor, actor.UserId).Error == nil {
		actorRole = auditActor.Role
	}
	// Audit only stable, non-secret metadata; neither request bodies nor JWTs.
	model.RecordAuditLog(c, model.AuditLog{Category: model.AuditCategorySecurity, Action: "aionui.remote_tunnel." + action,
		UserId: actor.UserId, ActorRole: actorRole, AuthMethod: "desktop", Success: err == nil,
		Status: status, Content: "Remote tunnel operation", Other: model.AuditOther{Op: &model.AuditOperation{
			Action: action, Params: model.AuditFields{"device_ref": common.AionUiDeviceAuditHash(actor.DeviceId)}}}})
	if err != nil {
		remoteTunnelError(c, err)
		return
	}
	if action == "revoke" {
		common.ApiSuccess(c, gin.H{"leaseId": result.LeaseId, "revoked": true})
		return
	}
	common.ApiSuccess(c, result)
}

func remoteTunnelError(c *gin.Context, err error) {
	status, code := serviceaionui.RemoteTunnelErrorCode(err)
	message := "Please try again later."
	if status == http.StatusBadRequest {
		message = "Invalid request"
	}
	if status == http.StatusForbidden {
		message = "Unauthorized, insufficient privileges"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message), gin.H{"code": code})
}

func RemoteTunnelDiscovery(c *gin.Context) {
	current := serviceaionui.DefaultRemoteTunnelService()
	if !current.ConfigResponse().Enabled {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=60")
	c.JSON(http.StatusOK, current.Discovery())
}

func RemoteTunnelJWKS(c *gin.Context) {
	current := serviceaionui.DefaultRemoteTunnelService()
	if !current.ConfigResponse().Enabled {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=60")
	c.JSON(http.StatusOK, current.JWKS())
}

func RemoteTunnelAdminRevoke(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	request, err := remoteTunnelRequest(c)
	if err != nil {
		remoteTunnelError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var device model.RemoteTunnelDevice
	err = model.DB.WithContext(ctx).Where("lease_id = ?", c.Param("id")).First(&device).Error
	if err != nil {
		remoteTunnelError(c, model.ErrRemoteTunnelNotFound)
		return
	}
	var owner model.User
	if err := model.DB.WithContext(ctx).Select("id", "role").First(&owner, device.UserId).Error; err != nil {
		remoteTunnelError(c, errors.New("storage unavailable"))
		return
	}
	if c.GetInt("role") != common.RoleRootUser && owner.Role >= c.GetInt("role") {
		remoteTunnelError(c, serviceaionui.ErrRemoteTunnelUnauthorized)
		return
	}
	proofContext, err := common.Marshal(service.AdminRemoteTunnelRevokeContext{UserID: device.UserId, LeaseID: device.LeaseId})
	if err != nil {
		remoteTunnelError(c, err)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeAdminRemoteTunnelRevoke, Context: proofContext}) == nil {
		return
	}
	actor := serviceaionui.DesktopTokenClaims{UserId: c.GetInt("id"), DeviceId: "administrator"}
	result, err := serviceaionui.DefaultRemoteTunnelService().Operate(ctx, actor, "revoke", device.LeaseId, request, true)
	if err != nil {
		remoteTunnelError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"leaseId": result.LeaseId, "revoked": true})
}
