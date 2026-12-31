package aionui

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/golang-jwt/jwt/v5"
)

type remoteTunnelPluginEnvelope struct {
	Version string         `json:"version"`
	Op      string         `json:"op"`
	Content map[string]any `json:"content"`
}

type remoteTunnelPluginUser struct {
	User  string            `json:"user"`
	Metas map[string]string `json:"metas"`
	RunId string            `json:"run_id"`
}

func (service *RemoteTunnelService) verifyCredential(ctx context.Context, raw string) (RemoteTunnelClaims, model.RemoteTunnelDevice, error) {
	var claims RemoteTunnelClaims
	var device model.RemoteTunnelDevice
	if !service.config.Enabled || service.db == nil || len(raw) > 16*1024 || raw == "" {
		return claims, device, ErrRemoteTunnelUnauthorized
	}
	parsed, err := jwt.ParseWithClaims(raw, &claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if token.Method != jwt.SigningMethodRS256 || !ok || service.config.VerificationKeys[kid] == nil || token.Header["jku"] != nil || token.Header["x5u"] != nil {
			return nil, ErrRemoteTunnelUnauthorized
		}
		return service.config.VerificationKeys[kid], nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(service.config.Issuer), jwt.WithAudience(service.config.Audience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(5*time.Second), jwt.WithTimeFunc(service.now))
	if err != nil || !parsed.Valid || claims.IssuedAt == nil || claims.NotBefore == nil || claims.ID == "" ||
		claims.ExpiresAt == nil || claims.ExpiresAt.Unix()-claims.IssuedAt.Unix() > RemoteTunnelLeaseTTL ||
		claims.Subject != "lease:"+claims.LeaseId || !remoteTunnelIdentifier.MatchString(claims.LeaseId) {
		return claims, device, ErrRemoteTunnelUnauthorized
	}
	device, err = model.GetRemoteTunnelLease(ctx, service.db, claims.LeaseId, "")
	if err != nil || device.RevokedAt != 0 || device.TombstoneAt != 0 || device.ExpiresAt <= service.now().Unix() ||
		device.Environment != service.config.Environment || device.SecurityGeneration != service.config.SecurityGeneration ||
		claims.Environment != device.Environment || claims.UserId != device.UserId || claims.DeviceId != device.DeviceId ||
		claims.InstanceId != device.InstanceId || claims.Subdomain != device.Subdomain || claims.ProxyName != "webui-"+device.LeaseId ||
		claims.SecurityGeneration != device.SecurityGeneration || claims.ExpiresAt.Unix() > device.ExpiresAt ||
		(len(service.config.AllowedUsers) > 0 && !service.config.AllowedUsers[device.UserId]) {
		return claims, device, ErrRemoteTunnelUnauthorized
	}
	return claims, device, nil
}

func remoteTunnelUserMatches(user remoteTunnelPluginUser, device model.RemoteTunnelDevice) bool {
	return user.User == "" && user.RunId == device.RunId && len(user.Metas) == 3 &&
		user.Metas["leaseId"] == device.LeaseId && user.Metas["deviceId"] == device.DeviceId && user.Metas["environment"] == device.Environment
}

func (service *RemoteTunnelService) authorizePlugin(ctx context.Context, envelope remoteTunnelPluginEnvelope) (map[string]any, error) {
	content := envelope.Content
	if envelope.Version != "0.1.0" || content == nil || !service.config.Enabled {
		return nil, ErrRemoteTunnelUnauthorized
	}
	raw, _ := content["privilege_key"].(string)
	if envelope.Op == "Login" {
		_, device, err := service.verifyCredential(ctx, raw)
		if err != nil {
			return nil, err
		}
		var login struct {
			User       string            `json:"user"`
			RunId      string            `json:"run_id"`
			Metas      map[string]string `json:"metas"`
			PoolCount  int               `json:"pool_count"`
			ClientSpec map[string]any    `json:"client_spec"`
		}
		encoded, err := common.Marshal(content)
		if err != nil {
			return nil, ErrRemoteTunnelUnauthorized
		}
		if common.Unmarshal(encoded, &login) != nil || login.User != "" || (login.RunId != "" && login.RunId != device.RunId) ||
			login.PoolCount > 5 || login.PoolCount < 0 || len(login.ClientSpec) > 0 {
			return nil, ErrRemoteTunnelUnauthorized
		}
		if !remoteTunnelUserMatches(remoteTunnelPluginUser{RunId: device.RunId, Metas: login.Metas}, device) {
			return nil, ErrRemoteTunnelUnauthorized
		}
		content["run_id"] = device.RunId
		return content, nil
	}
	var user remoteTunnelPluginUser
	encoded, err := common.Marshal(content["user"])
	if err != nil {
		return nil, ErrRemoteTunnelUnauthorized
	}
	if common.Unmarshal(encoded, &user) != nil || !remoteTunnelIdentifier.MatchString(user.RunId) {
		return nil, ErrRemoteTunnelUnauthorized
	}
	device, err := model.GetRemoteTunnelLease(ctx, service.db, "", user.RunId)
	if err != nil || !remoteTunnelUserMatches(user, device) || device.RevokedAt != 0 || device.TombstoneAt != 0 ||
		device.ExpiresAt <= service.now().Unix() || device.Environment != service.config.Environment ||
		device.SecurityGeneration != service.config.SecurityGeneration || (len(service.config.AllowedUsers) > 0 && !service.config.AllowedUsers[device.UserId]) {
		return nil, ErrRemoteTunnelUnauthorized
	}
	switch envelope.Op {
	case "Ping", "NewWorkConn":
		_, credentialDevice, err := service.verifyCredential(ctx, raw)
		if err != nil || credentialDevice.LeaseId != device.LeaseId || credentialDevice.RunId != device.RunId {
			return nil, ErrRemoteTunnelUnauthorized
		}
		if envelope.Op == "NewWorkConn" {
			runID, _ := content["run_id"].(string)
			if runID != device.RunId {
				return nil, ErrRemoteTunnelUnauthorized
			}
		}
		return nil, nil
	case "NewProxy":
		proxyName, _ := content["proxy_name"].(string)
		proxyType, _ := content["proxy_type"].(string)
		subdomain, _ := content["subdomain"].(string)
		if proxyName != "webui-"+device.LeaseId || proxyType != "http" || subdomain != device.Subdomain {
			return nil, ErrRemoteTunnelUnauthorized
		}
		allowed := []string{"user", "proxy_name", "proxy_type", "subdomain", "use_encryption", "use_compression", "bandwidth_limit", "bandwidth_limit_mode"}
		for field, value := range content {
			if slices.Contains(allowed, field) {
				continue
			}
			switch typed := value.(type) {
			case nil:
			case string:
				if typed != "" {
					return nil, ErrRemoteTunnelUnauthorized
				}
			case bool:
				if typed {
					return nil, ErrRemoteTunnelUnauthorized
				}
			case float64:
				if typed != 0 {
					return nil, ErrRemoteTunnelUnauthorized
				}
			case []any:
				if len(typed) != 0 {
					return nil, ErrRemoteTunnelUnauthorized
				}
			case map[string]any:
				if len(typed) != 0 {
					return nil, ErrRemoteTunnelUnauthorized
				}
			default:
				return nil, ErrRemoteTunnelUnauthorized
			}
		}
		content["bandwidth_limit"] = "10MB"
		content["bandwidth_limit_mode"] = "server"
		return content, nil
	case "CloseProxy":
		if content["proxy_name"] != "webui-"+device.LeaseId {
			return nil, ErrRemoteTunnelUnauthorized
		}
		// A delayed close cannot identify the current control generation.
		// It must never mutate authorization, ownership, quota, or online state.
		common.SysLog(common.LogText("Remote tunnel proxy closed (lease=%s)", device.LeaseId))
		return nil, nil
	default:
		return nil, ErrRemoteTunnelUnauthorized
	}
}

// InternalHandler is never registered on the public Gin engine. Network
// isolation is mandatory because the original frps plugin has no client-auth
// header or mTLS option.
func (service *RemoteTunnelService) InternalHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/aionui/frp", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
		defer cancel()
		body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 64*1024))
		var envelope remoteTunnelPluginEnvelope
		if err == nil {
			err = common.Unmarshal(body, &envelope)
		}
		if err == nil && (request.URL.Query().Get("op") != envelope.Op || request.URL.Query().Get("version") != envelope.Version) {
			err = ErrRemoteTunnelUnauthorized
		}
		var content map[string]any
		if err == nil {
			content, err = service.authorizePlugin(ctx, envelope)
		}
		response := map[string]any{"reject": err != nil, "unchange": content == nil}
		if err != nil {
			response["reject_reason"] = "remote tunnel authorization denied"
			op := envelope.Op
			if !slices.Contains([]string{"Login", "NewProxy", "Ping", "NewWorkConn", "CloseProxy"}, op) {
				op = "unknown"
			}
			peer, _, _ := net.SplitHostPort(request.RemoteAddr)
			common.SysLog(common.LogText("Remote tunnel authorization rejected (operation=%s, peer=%s)", op, peer))
		} else if content != nil {
			response["content"] = content
		}
		encoded, encodeErr := common.Marshal(response)
		if encodeErr != nil {
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = writer.Write(encoded)
	})
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	return mux
}

// InitializeRemoteTunnelListener binds before the public server is started, so
// an enabled but unavailable private TLS listener aborts startup.
func InitializeRemoteTunnelListener() (*http.Server, net.Listener, error) {
	config, err := LoadRemoteTunnelConfig()
	if err != nil {
		return nil, nil, err
	}
	service, err := NewRemoteTunnelService(model.DB, config)
	if err != nil {
		return nil, nil, err
	}
	ConfigureRemoteTunnelService(service)
	if !config.Enabled {
		return nil, nil, nil
	}
	certificate, err := tls.LoadX509KeyPair(config.InternalTLSCertFile, config.InternalTLSKeyFile)
	if err != nil {
		return nil, nil, errors.New("remote tunnel private listener certificate unavailable")
	}
	listener, err := tls.Listen("tcp", config.InternalAddr, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
	if err != nil {
		return nil, nil, errors.New("remote tunnel private listener unavailable")
	}
	server := &http.Server{Handler: service.InternalHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 * 1024}
	return server, listener, nil
}

// ErrorCode is a stable machine contract for the desktop, independent of text.
func RemoteTunnelErrorCode(err error) (int, string) {
	switch {
	case errors.Is(err, ErrRemoteTunnelDisabled):
		return http.StatusServiceUnavailable, "REMOTE_TUNNEL_DISABLED"
	case errors.Is(err, ErrRemoteTunnelRequest):
		return http.StatusBadRequest, "REMOTE_TUNNEL_REQUEST_INVALID"
	case errors.Is(err, ErrRemoteTunnelUnauthorized):
		return http.StatusForbidden, "REMOTE_TUNNEL_FORBIDDEN"
	case errors.Is(err, model.ErrRemoteTunnelNotFound):
		return http.StatusNotFound, "REMOTE_TUNNEL_LEASE_UNAVAILABLE"
	case errors.Is(err, model.ErrRemoteTunnelConflict):
		return http.StatusConflict, "DEVICE_ALREADY_CONNECTED"
	case errors.Is(err, model.ErrRemoteTunnelQuota):
		return http.StatusTooManyRequests, "REMOTE_TUNNEL_QUOTA_EXCEEDED"
	case errors.Is(err, model.ErrRemoteTunnelExpired):
		return http.StatusGone, "LEASE_STALE"
	default:
		return http.StatusServiceUnavailable, "REMOTE_TUNNEL_UNAVAILABLE"
	}
}
