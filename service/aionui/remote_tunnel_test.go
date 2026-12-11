package aionui_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoaionui "github.com/QuantumNous/new-api/dto/aionui"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	serviceaionui "github.com/QuantumNous/new-api/service/aionui"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type remoteTunnelFixture struct {
	db      *gorm.DB
	service *serviceaionui.RemoteTunnelService
	config  serviceaionui.RemoteTunnelConfig
	clock   atomic.Int64
	user    model.User
}

func newRemoteTunnelFixture(t *testing.T, database *gorm.DB) *remoteTunnelFixture {
	t.Helper()
	if database == nil {
		dsn := filepath.ToSlash(filepath.Join(t.TempDir(), "tunnels.db")) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
		var err error
		database, err = gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		sqlDB, err := database.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	}
	require.NoError(t, database.AutoMigrate(&model.User{}))
	require.NoError(t, model.MigrateRemoteTunnels(database))
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	fixture := &remoteTunnelFixture{db: database, config: serviceaionui.RemoteTunnelConfig{Enabled: true,
		Environment: "remote", Domain: "remote.huaqing.run", ServerAddr: "tunnel.remote.huaqing.run", ServerPort: 443,
		Issuer: "https://hth-test.example.com/api/aionui/frp/oidc", Audience: "hqbuddy-frp", KeyId: "test-key-20261201",
		PrivateKey: key, InternalAddr: "127.0.0.1:3002", SecurityGeneration: 1}}
	fixture.clock.Store(time.Now().UTC().Truncate(time.Second).Unix())
	fixture.service, err = serviceaionui.NewRemoteTunnelService(database, fixture.config,
		serviceaionui.RemoteTunnelServiceOptions{Now: func() time.Time { return time.Unix(fixture.clock.Load(), 0) }})
	require.NoError(t, err)
	fixtureID := sha256.Sum256([]byte(t.Name()))
	username := "rt-" + hex.EncodeToString(fixtureID[:7])
	fixture.user = model.User{Username: username, AffCode: username,
		Password: "unused-test-hash", Email: "remote@example.com", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, database.Where("username = ?", username).FirstOrCreate(&fixture.user).Error)
	return fixture
}

func (fixture *remoteTunnelFixture) actor(device string) serviceaionui.DesktopTokenClaims {
	return serviceaionui.DesktopTokenClaims{UserId: fixture.user.Id, DeviceId: device}
}

func remoteTunnelRequest(key string) dtoaionui.RemoteTunnelRequest {
	return dtoaionui.RemoteTunnelRequest{Environment: "remote", InstanceId: "desktop-instance-0001", IdempotencyKey: key}
}

func remoteTunnelPlugin(t *testing.T, handler http.Handler, op string, content map[string]any) map[string]any {
	t.Helper()
	body, err := common.Marshal(map[string]any{"version": "0.1.0", "op": op, "content": content})
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "https://private/internal/aionui/frp?version=0.1.0&op="+op, bytes.NewReader(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	var result map[string]any
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	return result
}

func remoteTunnelUser(device model.RemoteTunnelDevice) map[string]any {
	return map[string]any{"user": "", "run_id": device.RunId, "metas": map[string]string{
		"leaseId": device.LeaseId, "deviceId": device.DeviceId, "environment": device.Environment}}
}

func remoteTunnelLogin(lease dtoaionui.RemoteTunnelLeaseResponse, device model.RemoteTunnelDevice) map[string]any {
	return map[string]any{"privilege_key": lease.Credential, "metas": remoteTunnelUser(device)["metas"], "pool_count": 1}
}

func remoteTunnelProxy(device model.RemoteTunnelDevice) map[string]any {
	return map[string]any{"user": remoteTunnelUser(device), "proxy_name": "webui-" + device.LeaseId,
		"proxy_type": "http", "subdomain": device.Subdomain}
}

func TestRemoteTunnelLifecycleAndPluginContract(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	ctx := context.Background()
	actor := fixture.actor("installation-one")
	request := remoteTunnelRequest("create-request-0001")
	lease, err := fixture.service.Operate(ctx, actor, "create", "", request, false)
	require.NoError(t, err)
	assert.Equal(t, "https://"+lease.Subdomain+".remote.huaqing.run", lease.PublicURL)
	assert.Equal(t, 443, lease.ServerPort)
	assert.Equal(t, "tcp", lease.Transport)
	assert.Equal(t, 60, lease.RenewAfterSeconds)
	assert.Equal(t, time.Unix(fixture.clock.Load()+300, 0).UTC().Format(time.RFC3339), lease.ExpiresAt)
	repeated, err := fixture.service.Operate(ctx, actor, "create", "", request, false)
	require.NoError(t, err)
	assert.Equal(t, lease.LeaseId, repeated.LeaseId)
	assert.Equal(t, lease.ExpiresAt, repeated.ExpiresAt)
	conflicting := request
	conflicting.InstanceId = "other-instance-0002"
	_, err = fixture.service.Operate(ctx, actor, "create", "", conflicting, false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelConflict)
	_, err = fixture.service.Operate(ctx, actor, "create", "", remoteTunnelRequest("new-instance-request"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelConflict)
	device, err := model.GetRemoteTunnelLease(ctx, fixture.db, lease.LeaseId, "")
	require.NoError(t, err)
	handler := fixture.service.InternalHandler()
	login := remoteTunnelPlugin(t, handler, "Login", remoteTunnelLogin(lease, device))
	assert.Equal(t, false, login["reject"])
	assert.Equal(t, device.RunId, login["content"].(map[string]any)["run_id"])
	proxy := remoteTunnelPlugin(t, handler, "NewProxy", remoteTunnelProxy(device))
	assert.Equal(t, false, proxy["reject"])
	proxyContent := proxy["content"].(map[string]any)
	assert.Equal(t, "10MB", proxyContent["bandwidth_limit"])
	assert.Equal(t, "server", proxyContent["bandwidth_limit_mode"])
	assert.Equal(t, false, proxy["unchange"])
	assert.Equal(t, false, remoteTunnelPlugin(t, handler, "Ping", map[string]any{"user": remoteTunnelUser(device), "privilege_key": lease.Credential})["reject"])

	other, err := fixture.service.Operate(ctx, fixture.actor("installation-two"), "create", "", remoteTunnelRequest("create-other-device"), false)
	require.NoError(t, err)
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "Ping", map[string]any{"user": remoteTunnelUser(device), "privilege_key": other.Credential})["reject"])
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "NewWorkConn", map[string]any{"user": remoteTunnelUser(device), "run_id": device.RunId, "privilege_key": other.Credential})["reject"])
	assert.Equal(t, false, remoteTunnelPlugin(t, handler, "NewWorkConn", map[string]any{"user": remoteTunnelUser(device), "run_id": device.RunId, "privilege_key": lease.Credential})["reject"])
	badLogin := remoteTunnelLogin(lease, device)
	badLogin["run_id"] = "foreign-run-000000"
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "Login", badLogin)["reject"])

	fixture.clock.Add(60)
	renewRequest := remoteTunnelRequest("renew-request-0001")
	renewed, err := fixture.service.Operate(ctx, actor, "renew", lease.LeaseId, renewRequest, false)
	require.NoError(t, err)
	assert.NotEqual(t, lease.ExpiresAt, renewed.ExpiresAt)
	assert.Equal(t, 60, renewed.RenewAfterSeconds)
	assert.Equal(t, time.Unix(fixture.clock.Load()+300, 0).UTC().Format(time.RFC3339), renewed.ExpiresAt)
	repeatedRenew, err := fixture.service.Operate(ctx, actor, "renew", lease.LeaseId, renewRequest, false)
	require.NoError(t, err)
	assert.Equal(t, renewed.ExpiresAt, repeatedRenew.ExpiresAt)
	wrongInstance := remoteTunnelRequest("wrong-instance-key")
	wrongInstance.InstanceId = "different-instance-0002"
	_, err = fixture.service.Operate(ctx, actor, "renew", lease.LeaseId, wrongInstance, false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelNotFound)
	_, err = fixture.service.Operate(ctx, fixture.actor("installation-two"), "revoke", lease.LeaseId, remoteTunnelRequest("cross-device-revoke"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelNotFound)
	fixture.clock.Add(5)
	_, err = fixture.service.Operate(ctx, actor, "revoke", lease.LeaseId, remoteTunnelRequest("revoke-request-0001"), false)
	require.NoError(t, err)
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "Ping", map[string]any{"user": remoteTunnelUser(device), "privilege_key": renewed.Credential})["reject"])
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "NewProxy", remoteTunnelProxy(device))["reject"])
	_, err = fixture.service.Operate(ctx, actor, "renew", lease.LeaseId, remoteTunnelRequest("late-renew-request"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelExpired)
	replacement, err := fixture.service.Operate(ctx, actor, "create", "", remoteTunnelRequest("replacement-create"), false)
	require.NoError(t, err)
	assert.Equal(t, lease.PublicURL, replacement.PublicURL)
	assert.NotEqual(t, lease.LeaseId, replacement.LeaseId)
	_, err = fixture.service.Operate(ctx, actor, "revoke", lease.LeaseId, remoteTunnelRequest("revoke-request-0001"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelNotFound)
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "Login", remoteTunnelLogin(lease, device))["reject"])
}

func TestRemoteTunnelRejectsUnauthorizedProxyAndCredentials(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	lease, err := fixture.service.Operate(context.Background(), fixture.actor("device-one"), "create", "", remoteTunnelRequest("create-denial-tests"), false)
	require.NoError(t, err)
	device, err := model.GetRemoteTunnelLease(context.Background(), fixture.db, lease.LeaseId, "")
	require.NoError(t, err)
	handler := fixture.service.InternalHandler()
	for _, test := range []struct {
		name, field string
		value       any
	}{
		{"foreign subdomain", "subdomain", "other-device"}, {"TCP", "proxy_type", "tcp"}, {"foreign name", "proxy_name", "other-proxy"},
		{"custom domain", "custom_domains", []string{"external.example.com"}}, {"group", "group", "shared"},
		{"location", "locations", []string{"/admin"}}, {"host rewrite", "host_header_rewrite", "localhost"},
		{"request headers", "headers", map[string]string{"Authorization": "secret"}}, {"response headers", "response_headers", map[string]string{"Set-Cookie": "secret"}},
		{"HTTP basic auth", "http_user", "user"}, {"TCP port", "remote_port", 18080}, {"HTTP routing user", "route_by_http_user", "user"},
	} {
		t.Run(test.name, func(t *testing.T) {
			content := remoteTunnelProxy(device)
			content[test.field] = test.value
			assert.Equal(t, true, remoteTunnelPlugin(t, handler, "NewProxy", content)["reject"])
		})
	}
	foreign := remoteTunnelUser(device)
	foreign["run_id"] = "foreign-run-00000"
	content := remoteTunnelProxy(device)
	content["user"] = foreign
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "NewProxy", content)["reject"])
	wrongSigned := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": fixture.config.Issuer, "exp": fixture.clock.Load() + 300})
	wrongToken, err := wrongSigned.SignedString([]byte("not-a-real-key"))
	require.NoError(t, err)
	badLogin := remoteTunnelLogin(lease, device)
	badLogin["privilege_key"] = wrongToken
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "Login", badLogin)["reject"])
	fixture.clock.Add(299)
	assert.Equal(t, false, remoteTunnelPlugin(t, handler, "Login", remoteTunnelLogin(lease, device))["reject"])
	fixture.clock.Add(1)
	assert.Equal(t, true, remoteTunnelPlugin(t, handler, "Login", remoteTunnelLogin(lease, device))["reject"])
	_, err = fixture.service.Operate(context.Background(), fixture.actor("device-one"), "renew", lease.LeaseId, remoteTunnelRequest("expired-renew-key"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelExpired)
}

func TestRemoteTunnelAPIContractAndPrivateRouteIsolation(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	oldDB, oldLog, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldService := serviceaionui.DefaultRemoteTunnelService()
	model.DB = fixture.db
	model.LOG_DB = fixture.db
	common.RedisEnabled = false
	serviceaionui.ConfigureRemoteTunnelService(fixture.service)
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLog
		common.RedisEnabled = oldRedis
		serviceaionui.ConfigureRemoteTunnelService(oldService)
	})
	require.NoError(t, fixture.db.AutoMigrate(&model.Token{}, &model.AuditLog{}))
	auth := serviceaionui.DefaultDesktopAuthService()
	code, err := auth.IssueCode(&fixture.user, "http://127.0.0.1:49152/hth/callback", "state-remote-tunnel-123")
	require.NoError(t, err)
	login, err := auth.ExchangeCode(dtoaionui.DesktopTokenRequest{Code: code, DeviceId: "api-device-0001"})
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	router.RegisterAionUiRouter(engine.Group("/api"))
	call := func(method, path string, body any, token string) *httptest.ResponseRecorder {
		data, encodeErr := common.Marshal(body)
		require.NoError(t, encodeErr)
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		return out
	}
	assert.Equal(t, http.StatusUnauthorized, call(http.MethodGet, "/api/aionui/remote-tunnels/config", nil, "").Code)
	config := call(http.MethodGet, "/api/aionui/remote-tunnels/config", nil, login.AccessToken)
	require.Equal(t, http.StatusOK, config.Code)
	assert.Contains(t, config.Body.String(), `"enabled":true`)
	assert.Contains(t, config.Body.String(), `"leaseTTLSeconds":300`)
	assert.Contains(t, config.Body.String(), `"renewAfterSeconds":60`)
	body := remoteTunnelRequest("api-create-request")
	created := call(http.MethodPost, "/api/aionui/remote-tunnels/leases", body, login.AccessToken)
	require.Equal(t, http.StatusOK, created.Code)
	var envelope struct {
		Success bool                                `json:"success"`
		Data    dtoaionui.RemoteTunnelLeaseResponse `json:"data"`
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &envelope))
	require.True(t, envelope.Success)
	assert.NotEmpty(t, envelope.Data.Credential)
	_, err = time.Parse(time.RFC3339, envelope.Data.ExpiresAt)
	require.NoError(t, err)
	assert.Equal(t, "no-store", created.Header().Get("Cache-Control"))
	assert.Equal(t, http.StatusNotFound, call(http.MethodPost, "/internal/aionui/frp", map[string]any{}, "").Code)
	invalid := call(http.MethodPost, "/api/aionui/remote-tunnels/leases", map[string]any{"environment": "remote", "instanceId": "instance-0001", "idempotencyKey": "invalid-request-key", "userId": fixture.user.Id}, login.AccessToken)
	assert.Equal(t, http.StatusBadRequest, invalid.Code)
	assert.Equal(t, http.StatusUnauthorized, call(http.MethodPost, "/api/aionui/remote-tunnels/admin/leases/"+envelope.Data.LeaseId+"/revoke", body, login.AccessToken).Code)
	jwks := call(http.MethodGet, "/api/aionui/frp/oidc/jwks", nil, "")
	require.Equal(t, http.StatusOK, jwks.Code)
	assert.Contains(t, jwks.Body.String(), `"kty":"RSA"`)
	assert.NotContains(t, jwks.Body.String(), `"d":`)
	discovery := call(http.MethodGet, "/api/aionui/frp/oidc/.well-known/openid-configuration", nil, "")
	assert.Equal(t, http.StatusOK, discovery.Code)
	disabled, err := serviceaionui.NewRemoteTunnelService(nil, serviceaionui.RemoteTunnelConfig{})
	require.NoError(t, err)
	serviceaionui.ConfigureRemoteTunnelService(disabled)
	assert.JSONEq(t, `{"success":true,"message":"","data":{"enabled":false}}`, call(http.MethodGet, "/api/aionui/remote-tunnels/config", nil, login.AccessToken).Body.String())
}

func TestRemoteTunnelEarlierRenewalReplayAndRetention(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	ctx := context.Background()
	actor := fixture.actor("idempotent-renewal-device")
	created, err := fixture.service.Operate(ctx, actor, "create", "", remoteTunnelRequest("idempotent-create-key"), false)
	require.NoError(t, err)
	fixture.clock.Add(60)
	firstRequest := remoteTunnelRequest("idempotent-renewal-first")
	first, err := fixture.service.Operate(ctx, actor, "renew", created.LeaseId, firstRequest, false)
	require.NoError(t, err)
	fixture.clock.Add(60)
	second, err := fixture.service.Operate(ctx, actor, "renew", created.LeaseId, remoteTunnelRequest("idempotent-renewal-second"), false)
	require.NoError(t, err)
	repeated, err := fixture.service.Operate(ctx, actor, "renew", created.LeaseId, firstRequest, false)
	require.NoError(t, err)
	assert.Equal(t, first.ExpiresAt, repeated.ExpiresAt)
	require.NotEqual(t, first.ExpiresAt, second.ExpiresAt)
	device, err := model.GetRemoteTunnelLease(ctx, fixture.db, created.LeaseId, "")
	require.NoError(t, err)
	assert.Equal(t, second.ExpiresAt, time.Unix(device.ExpiresAt, 0).UTC().Format(time.RFC3339))

	expired := model.RemoteTunnelOperation{
		OperationHash: strings.Repeat("b", 64), RequestHash: strings.Repeat("c", 64),
		LeaseId: created.LeaseId, Action: "renew", ExpiresAt: fixture.clock.Load() - 24*60*60 - 1,
	}
	require.NoError(t, fixture.db.Create(&expired).Error)
	boundary := expired
	boundary.Id = 0
	boundary.OperationHash = strings.Repeat("d", 64)
	boundary.ExpiresAt++
	require.NoError(t, fixture.db.Create(&boundary).Error)
	_, err = fixture.service.Operate(ctx, actor, "renew", created.LeaseId, remoteTunnelRequest("idempotent-retention-trigger"), false)
	require.NoError(t, err)
	var count int64
	require.NoError(t, fixture.db.Model(&model.RemoteTunnelOperation{}).Where("id = ?", expired.Id).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, fixture.db.Model(&model.RemoteTunnelOperation{}).Where("id = ?", boundary.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count, "idempotency remains valid through the 24-hour retention boundary")
	repeated, err = fixture.service.Operate(ctx, actor, "renew", created.LeaseId, firstRequest, false)
	require.NoError(t, err)
	assert.Equal(t, first.ExpiresAt, repeated.ExpiresAt)
}

func TestRemoteTunnelConfigurationAndAdminProofBinding(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	for _, key := range []string{"ENVIRONMENT", "DOMAIN", "SERVER_ADDR", "SERVER_PORT", "ISSUER", "AUDIENCE", "KEY_ID",
		"INTERNAL_ADDR", "INTERNAL_TLS_CERT_FILE", "INTERNAL_TLS_KEY_FILE", "SECURITY_GENERATION", "SIGNING_KEY_FILE",
		"VERIFICATION_KEYS_FILE", "ALLOWED_USER_IDS"} {
		t.Setenv("HQBUDDY_REMOTE_TUNNEL_"+key, "")
		t.Setenv("AIONUI_REMOTE_TUNNEL_"+key, "ignored-legacy-value")
	}
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_ENABLED", "")
	t.Setenv("AIONUI_REMOTE_TUNNEL_ENABLED", "true")
	config, err := serviceaionui.LoadRemoteTunnelConfig()
	require.NoError(t, err)
	assert.False(t, config.Enabled)
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_ENABLED", "false")
	config, err = serviceaionui.LoadRemoteTunnelConfig()
	require.NoError(t, err)
	assert.False(t, config.Enabled)
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_ENABLED", "true")
	config, err = serviceaionui.LoadRemoteTunnelConfig()
	require.Error(t, err)
	assert.True(t, config.Enabled)
	assert.Equal(t, "remote", config.Environment)
	assert.Equal(t, "hqbuddy-frp", config.Audience)
	assert.Equal(t, "remote.huaqing.run", config.Domain)
	assert.Equal(t, "tunnel.remote.huaqing.run", config.ServerAddr)
	keyPath := filepath.Join(t.TempDir(), "signing.pem")
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(fixture.config.PrivateKey)}), 0600))
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_SIGNING_KEY_FILE", keyPath)
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_KEY_ID", fixture.config.KeyId)
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_ISSUER", "http://insecure.example.com/api/aionui/frp/oidc")
	_, err = serviceaionui.LoadRemoteTunnelConfig()
	require.Error(t, err)
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_ISSUER", fixture.config.Issuer)
	certificatePath := filepath.Join(t.TempDir(), "internal.crt")
	certificate := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"localhost"},
		NotBefore: time.Unix(fixture.clock.Load()-60, 0), NotAfter: time.Unix(fixture.clock.Load()+600, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	certificateDER, err := x509.CreateCertificate(rand.Reader, certificate, certificate, &fixture.config.PrivateKey.PublicKey, fixture.config.PrivateKey)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(certificatePath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificateDER}), 0600))
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_INTERNAL_TLS_CERT_FILE", certificatePath)
	t.Setenv("HQBUDDY_REMOTE_TUNNEL_INTERNAL_TLS_KEY_FILE", keyPath)
	config, err = serviceaionui.LoadRemoteTunnelConfig()
	require.NoError(t, err)
	assert.True(t, config.Enabled)
	assert.Equal(t, "remote", config.Environment)
	assert.Equal(t, "hqbuddy-frp", config.Audience)
	assert.Equal(t, fixture.config.KeyId, config.KeyId)
	assert.Equal(t, fixture.config.Issuer, config.Issuer)
	assert.Empty(t, config.AllowedUsers)
	assert.Len(t, config.VerificationKeys, 1)
	contextOne, err := common.Marshal(service.AdminRemoteTunnelRevokeContext{UserID: fixture.user.Id, LeaseID: "abcdefghijklmnop234567ab"})
	require.NoError(t, err)
	contextTwo, err := common.Marshal(service.AdminRemoteTunnelRevokeContext{UserID: fixture.user.Id, LeaseID: "abcdefghijklmnop234567cd"})
	require.NoError(t, err)
	bindingOne, err := service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeAdminRemoteTunnelRevoke, Context: contextOne})
	require.NoError(t, err)
	bindingTwo, err := service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeAdminRemoteTunnelRevoke, Context: contextTwo})
	require.NoError(t, err)
	assert.NotEqual(t, bindingOne.ContextHash, bindingTwo.ContextHash)
	_, err = service.BindVerificationOperation(service.VerificationOperation{Scope: service.VerificationScopeAdminRemoteTunnelRevoke, Context: []byte(`{"user_id":1,"lease_id":"../../admin"}`)})
	assert.Error(t, err)
}

func requireRemoteTunnelSchemaIndexes(t *testing.T, db *gorm.DB) {
	t.Helper()
	type indexExpectation struct {
		name    string
		columns []string
		unique  bool
	}
	for _, table := range []struct {
		model   any
		indexes []indexExpectation
	}{
		{&model.RemoteTunnelDevice{}, []indexExpectation{
			{"uq_agent_client_remote_tunnel_scope", []string{"scope_hash"}, true},
			{"uq_agent_client_remote_tunnel_domain", []string{"subdomain"}, true},
			{"uq_agent_client_remote_tunnel_lease", []string{"lease_id"}, true},
			{"uq_agent_client_remote_tunnel_run", []string{"run_id"}, true},
			{"idx_agent_client_remote_tunnel_active", []string{"environment", "revoked_at", "tombstone_at", "expires_at"}, false},
			{"idx_agent_client_remote_tunnel_user_active", []string{"environment", "user_id", "revoked_at", "tombstone_at", "expires_at"}, false},
		}},
		{&model.RemoteTunnelOperation{}, []indexExpectation{
			{"uq_agent_client_remote_tunnel_operation", []string{"operation_hash"}, true},
			{"idx_agent_client_remote_tunnel_operation_expiry", []string{"expires_at", "id"}, false},
		}},
		{&model.RemoteTunnelQuotaAnchor{}, []indexExpectation{
			{"uq_agent_client_remote_tunnel_quota_scope", []string{"scope_hash"}, true},
		}},
	} {
		indexes, err := db.Migrator().GetIndexes(table.model)
		require.NoError(t, err)
		byName := make(map[string]gorm.Index, len(indexes))
		for _, index := range indexes {
			byName[index.Name()] = index
		}
		for _, expected := range table.indexes {
			index, ok := byName[expected.name]
			require.True(t, ok, "missing query/uniqueness index %s", expected.name)
			unique, known := index.Unique()
			require.True(t, known, "index uniqueness must be readable: %s", expected.name)
			assert.Equal(t, expected.unique, unique, expected.name)
			columns := index.Columns()
			if db.Dialector.Name() == "postgres" {
				// GORM's PostgreSQL metadata does not preserve index key order.
				columns = nil
				require.NoError(t, db.Raw(`
SELECT attribute.attname
FROM pg_catalog.pg_index AS index_meta
CROSS JOIN LATERAL unnest(index_meta.indkey) WITH ORDINALITY AS index_column(attnum, ordinal_position)
JOIN pg_catalog.pg_attribute AS attribute
  ON attribute.attrelid = index_meta.indrelid AND attribute.attnum = index_column.attnum
WHERE index_meta.indexrelid = to_regclass(?)
ORDER BY index_column.ordinal_position
`, expected.name).Scan(&columns).Error)
			}
			assert.Equal(t, expected.columns, columns, expected.name)
		}
	}
}

// TestRemoteTunnelDatabaseMatrix uses dedicated disposable schemas supplied by
// the operator. It drops only this feature's old/new tables, never shared data.
func TestRemoteTunnelDatabaseMatrix(t *testing.T) {
	for _, test := range []struct {
		name, variable string
		dialect        common.DatabaseType
	}{
		{"sqlite", "", common.DatabaseTypeSQLite}, {"mysql", "REMOTE_TUNNEL_TEST_MYSQL_DSN", common.DatabaseTypeMySQL},
		{"postgres", "REMOTE_TUNNEL_TEST_POSTGRES_DSN", common.DatabaseTypePostgreSQL},
	} {
		t.Run(test.name, func(t *testing.T) {
			oldType := common.MainDatabaseType()
			common.SetMainDatabaseType(test.dialect)
			t.Cleanup(func() { common.SetMainDatabaseType(oldType) })
			var dialector gorm.Dialector
			if test.name == "sqlite" {
				dialector = sqlite.Open(filepath.ToSlash(filepath.Join(t.TempDir(), "matrix.db")) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate")
			} else {
				dsn := os.Getenv(test.variable)
				if dsn == "" {
					t.Skip(test.variable + " is not configured")
				}
				if test.name == "mysql" {
					dialector = mysql.Open(dsn)
				} else {
					dialector = postgres.Open(dsn)
				}
			}
			db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			require.NoError(t, db.Migrator().DropTable(&model.RemoteTunnelOperation{}, &model.RemoteTunnelDevice{}, &model.RemoteTunnelQuotaAnchor{}))
			require.NoError(t, db.Migrator().DropTable("aionui_remote_tunnel_operations", "aionui_remote_tunnel_devices", "aionui_remote_tunnel_quota_anchors"))
			require.NoError(t, db.AutoMigrate(&model.User{}))
			// Fresh migration preserves unrelated account data and is repeatable.
			legacy := model.User{Username: "legacy-" + test.name, AffCode: "legacy-" + test.name, Email: "legacy@example.com", Password: "preserved-password-hash", Role: 1, Status: 1}
			require.NoError(t, db.Unscoped().Where("username = ?", legacy.Username).Delete(&model.User{}).Error)
			require.NoError(t, db.Create(&legacy).Error)
			require.NoError(t, model.MigrateRemoteTunnels(db))
			require.NoError(t, model.MigrateRemoteTunnels(db))
			requireRemoteTunnelSchemaIndexes(t, db)
			require.NoError(t, db.Migrator().DropTable(&model.RemoteTunnelOperation{}, &model.RemoteTunnelDevice{}, &model.RemoteTunnelQuotaAnchor{}))

			// Keep the previous table/index namespace and sample data in place.
			// Migration must create independent tables without reading/copying it.
			legacyDevice := struct {
				Id          int64  `gorm:"primaryKey"`
				ScopeHash   string `gorm:"type:char(64);uniqueIndex:uq_remote_tunnel_scope"`
				Environment string `gorm:"type:varchar(32);index:idx_remote_tunnel_active,priority:1"`
				UserId      int    `gorm:"index:idx_remote_tunnel_owner"`
				Subdomain   string `gorm:"type:varchar(63);uniqueIndex:uq_remote_tunnel_domain"`
				LeaseId     string `gorm:"type:varchar(64);uniqueIndex:uq_remote_tunnel_lease"`
				RunId       string `gorm:"type:varchar(64);uniqueIndex:uq_remote_tunnel_run"`
				ExpiresAt   int64  `gorm:"index:idx_remote_tunnel_active,priority:2"`
			}{ScopeHash: strings.Repeat("a", 64), Environment: "remote", UserId: legacy.Id,
				Subdomain: "legacy-device", LeaseId: "legacy-lease", RunId: "legacy-run", ExpiresAt: time.Now().Unix() + 300}
			legacyOperation := struct {
				Id            int64  `gorm:"primaryKey"`
				OperationHash string `gorm:"type:char(64);uniqueIndex:uq_remote_tunnel_operation"`
				LeaseId       string `gorm:"type:varchar(64)"`
				ExpiresAt     int64  `gorm:"index:idx_remote_tunnel_operation_expiry"`
			}{OperationHash: strings.Repeat("b", 64), LeaseId: legacyDevice.LeaseId, ExpiresAt: legacyDevice.ExpiresAt}
			legacyAnchor := struct {
				Id        int64  `gorm:"primaryKey"`
				ScopeHash string `gorm:"type:char(64);uniqueIndex:uq_remote_tunnel_quota_scope"`
				Revision  int64
			}{ScopeHash: "remote", Revision: 17}
			legacyTables := []struct {
				name     string
				record   any
				snapshot []byte
			}{
				{name: "aionui_remote_tunnel_devices", record: &legacyDevice},
				{name: "aionui_remote_tunnel_operations", record: &legacyOperation},
				{name: "aionui_remote_tunnel_quota_anchors", record: &legacyAnchor},
			}
			for i := range legacyTables {
				table := &legacyTables[i]
				require.NoError(t, db.Table(table.name).AutoMigrate(table.record))
				require.NoError(t, db.Table(table.name).Create(table.record).Error)
				// Capture the stored representation, including CHAR padding.
				require.NoError(t, db.Table(table.name).First(table.record).Error)
				table.snapshot, err = common.Marshal(table.record)
				require.NoError(t, err)
			}
			require.NoError(t, model.MigrateRemoteTunnels(db))
			require.NoError(t, model.MigrateRemoteTunnels(db))
			requireRemoteTunnelSchemaIndexes(t, db)
			for _, table := range []string{"agent_client_remote_tunnel_devices", "agent_client_remote_tunnel_operations", "agent_client_remote_tunnel_quota_anchors"} {
				require.True(t, db.Migrator().HasTable(table))
				var count int64
				require.NoError(t, db.Table(table).Count(&count).Error)
				assert.Zero(t, count, "old data must not be copied into %s", table)
			}
			_, err = model.GetRemoteTunnelLease(context.Background(), db, legacyDevice.LeaseId, "")
			assert.ErrorIs(t, err, model.ErrRemoteTunnelNotFound)
			var retained model.User
			require.NoError(t, db.First(&retained, legacy.Id).Error)
			assert.Equal(t, legacy.Password, retained.Password)
			fixture := newRemoteTunnelFixture(t, db)
			actor := fixture.actor("matrix-device-one")
			lease, err := fixture.service.Operate(context.Background(), actor, "create", "", remoteTunnelRequest("matrix-create-key"), false)
			require.NoError(t, err)
			device, err := model.GetRemoteTunnelLease(context.Background(), db, lease.LeaseId, "")
			require.NoError(t, err)
			require.NoError(t, model.MigrateRemoteTunnels(db))
			require.NoError(t, model.MigrateRemoteTunnels(db))
			after, err := model.GetRemoteTunnelLease(context.Background(), db, lease.LeaseId, "")
			require.NoError(t, err)
			assert.Equal(t, device.Subdomain, after.Subdomain)
			assert.Equal(t, device.ExpiresAt, after.ExpiresAt)
			assert.Equal(t, device.Revision, after.Revision)
			duplicate := device
			duplicate.Id = 0
			duplicate.ScopeHash = strings.Repeat("d", 64)
			duplicate.LeaseId = "different-lease"
			duplicate.RunId = "different-run"
			assert.Error(t, db.Create(&duplicate).Error, "domain ownership must remain unique")

			var start sync.WaitGroup
			start.Add(1)
			results := make(chan error, 4)
			var workers sync.WaitGroup
			for i := range 4 {
				workers.Go(func() {
					start.Wait()
					_, err := fixture.service.Operate(context.Background(), fixture.actor(fmt.Sprintf("quota-device-%d", i)),
						"create", "", remoteTunnelRequest(fmt.Sprintf("quota-request-%04d", i)), false)
					results <- err
				})
			}
			start.Done()
			workers.Wait()
			close(results)
			success, limited := 0, 0
			for err := range results {
				if err == nil {
					success++
				} else if errors.Is(err, model.ErrRemoteTunnelQuota) {
					limited++
				} else {
					require.NoError(t, err)
				}
			}
			// The first lease already occupies one of this user's three slots.
			assert.Equal(t, 2, success)
			assert.Equal(t, 2, limited)
			_, err = fixture.service.Operate(context.Background(), actor, "revoke", lease.LeaseId, remoteTunnelRequest("matrix-revoke-key"), false)
			require.NoError(t, err)
			_, err = fixture.service.Operate(context.Background(), actor, "renew", lease.LeaseId, remoteTunnelRequest("matrix-late-renew"), false)
			assert.ErrorIs(t, err, model.ErrRemoteTunnelExpired)
			for _, table := range legacyTables {
				require.True(t, db.Migrator().HasTable(table.name))
				var count int64
				require.NoError(t, db.Table(table.name).Count(&count).Error)
				assert.EqualValues(t, 1, count)
				require.NoError(t, db.Table(table.name).First(table.record).Error)
				snapshot, err := common.Marshal(table.record)
				require.NoError(t, err)
				assert.JSONEq(t, string(table.snapshot), string(snapshot), table.name)
			}
			var version string
			if test.name == "sqlite" {
				require.NoError(t, db.Raw("SELECT sqlite_version()").Scan(&version).Error)
			} else {
				require.NoError(t, db.Raw("SELECT version()").Scan(&version).Error)
			}
			t.Logf("Verified %s: %s; fresh/legacy coexistence/repeated migration/index metadata/ownership/concurrent quota/revoke replay", test.name, version)
		})
	}
}

func TestRemoteTunnelJWTContainsOnlyScopedClaims(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	lease, err := fixture.service.Operate(context.Background(), fixture.actor("claim-device-one"), "create", "", remoteTunnelRequest("claims-request-key"), false)
	require.NoError(t, err)
	parts := strings.Split(lease.Credential, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, common.Unmarshal(payload, &claims))
	assert.Equal(t, "lease:"+lease.LeaseId, claims["sub"])
	assert.Equal(t, fixture.config.Issuer, claims["iss"])
	assert.Equal(t, "remote", claims["environment"])
	assert.Equal(t, []any{"hqbuddy-frp"}, claims["aud"])
	assert.Equal(t, float64(fixture.clock.Load()+300), claims["exp"])
	assert.Equal(t, float64(300), claims["exp"].(float64)-claims["iat"].(float64))
	assert.NotContains(t, claims, "desktop_token")
	assert.NotContains(t, claims, "personal_api_key")
	require.NoError(t, fixture.db.Model(&model.User{}).Where("id = ?", fixture.user.Id).Update("status", common.UserStatusDisabled).Error)
	_, err = fixture.service.Operate(context.Background(), fixture.actor("claim-device-one"), "renew", lease.LeaseId, remoteTunnelRequest("disabled-account-renew"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelNotFound)
	device := model.RemoteTunnelDevice{}
	require.NoError(t, fixture.db.Where("lease_id = ?", lease.LeaseId).First(&device).Error)
	assert.Equal(t, true, remoteTunnelPlugin(t, fixture.service.InternalHandler(), "Login", remoteTunnelLogin(lease, device))["reject"])
}

func TestRemoteTunnelSignedClaimsAndKeyRotation(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	actor := fixture.actor("rotating-device")
	lease, err := fixture.service.Operate(context.Background(), actor, "create", "", remoteTunnelRequest("rotation-create-key"), false)
	require.NoError(t, err)
	device, err := model.GetRemoteTunnelLease(context.Background(), fixture.db, lease.LeaseId, "")
	require.NoError(t, err)
	parts := strings.Split(lease.Credential, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	// Isolate the signed lifetime limit from the independently checked DB expiry.
	require.NoError(t, fixture.db.Model(&model.RemoteTunnelDevice{}).Where("id = ?", device.Id).
		Update("expires_at", fixture.clock.Load()+600).Error)
	for _, test := range []struct {
		name   string
		change func(*serviceaionui.RemoteTunnelClaims, *jwt.Token)
	}{
		{"wrong audience", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) {
			c.Audience = jwt.ClaimStrings{"aionui-frp-test"}
		}},
		{"wrong environment", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) {
			c.Environment = "remote-test"
		}},
		{"wrong issuer", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) { c.Issuer = "https://untrusted.example.com" }},
		{"wrong key ID", func(_ *serviceaionui.RemoteTunnelClaims, t *jwt.Token) { t.Header["kid"] = "unknown-key-id" }},
		{"external key URL", func(_ *serviceaionui.RemoteTunnelClaims, t *jwt.Token) {
			t.Header["jku"] = "https://untrusted.example.com/jwks"
		}},
		{"wrong subject", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) { c.Subject = "lease:other" }},
		{"wrong instance", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) { c.InstanceId = "another-instance" }},
		{"wrong generation", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) { c.SecurityGeneration++ }},
		{"missing expiry", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) { c.ExpiresAt = nil }},
		{"future issue", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) {
			c.IssuedAt = jwt.NewNumericDate(time.Unix(fixture.clock.Load()+30, 0))
		}},
		{"extended lifetime", func(c *serviceaionui.RemoteTunnelClaims, _ *jwt.Token) {
			c.ExpiresAt = jwt.NewNumericDate(time.Unix(fixture.clock.Load()+301, 0))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var claims serviceaionui.RemoteTunnelClaims
			require.NoError(t, common.Unmarshal(payload, &claims))
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, &claims)
			token.Header["kid"] = fixture.config.KeyId
			test.change(&claims, token)
			signed, err := token.SignedString(fixture.config.PrivateKey)
			require.NoError(t, err)
			content := remoteTunnelLogin(lease, device)
			content["privilege_key"] = signed
			assert.Equal(t, true, remoteTunnelPlugin(t, fixture.service.InternalHandler(), "Login", content)["reject"])
		})
	}
	rotatedKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	rotated := fixture.config
	rotated.KeyId = "rotation-key-new"
	rotated.PrivateKey = rotatedKey
	rotated.VerificationKeys = map[string]*rsa.PublicKey{
		fixture.config.KeyId: &fixture.config.PrivateKey.PublicKey, rotated.KeyId: &rotatedKey.PublicKey}
	newService, err := serviceaionui.NewRemoteTunnelService(fixture.db, rotated, serviceaionui.RemoteTunnelServiceOptions{
		Now: func() time.Time { return time.Unix(fixture.clock.Load(), 0) }})
	require.NoError(t, err)
	assert.Equal(t, false, remoteTunnelPlugin(t, newService.InternalHandler(), "Login", remoteTunnelLogin(lease, device))["reject"])
	keys := newService.JWKS()["keys"].([]any)
	assert.Len(t, keys, 2)
	rotated.VerificationKeys = map[string]*rsa.PublicKey{rotated.KeyId: &rotatedKey.PublicKey}
	removedService, err := serviceaionui.NewRemoteTunnelService(fixture.db, rotated, serviceaionui.RemoteTunnelServiceOptions{
		Now: func() time.Time { return time.Unix(fixture.clock.Load(), 0) }})
	require.NoError(t, err)
	assert.Equal(t, true, remoteTunnelPlugin(t, removedService.InternalHandler(), "Login", remoteTunnelLogin(lease, device))["reject"])
}

func TestRemoteTunnelConcurrentRenewRevokeAndStorageFailure(t *testing.T) {
	fixture := newRemoteTunnelFixture(t, nil)
	ctx := context.Background()
	actor := fixture.actor("racing-device")
	lease, err := fixture.service.Operate(ctx, actor, "create", "", remoteTunnelRequest("race-create-key"), false)
	require.NoError(t, err)
	device, err := model.GetRemoteTunnelLease(ctx, fixture.db, lease.LeaseId, "")
	require.NoError(t, err)
	var ready sync.WaitGroup
	ready.Add(1)
	var workers sync.WaitGroup
	renewResult, revokeResult := make(chan error, 1), make(chan error, 1)
	workers.Go(func() {
		ready.Wait()
		_, err := fixture.service.Operate(ctx, actor, "renew", lease.LeaseId, remoteTunnelRequest("race-renew-key"), false)
		renewResult <- err
	})
	workers.Go(func() {
		ready.Wait()
		_, err := fixture.service.Operate(ctx, actor, "revoke", lease.LeaseId, remoteTunnelRequest("race-revoke-key"), false)
		revokeResult <- err
	})
	ready.Done()
	workers.Wait()
	require.NoError(t, <-revokeResult)
	renewErr := <-renewResult
	assert.True(t, renewErr == nil || errors.Is(renewErr, model.ErrRemoteTunnelExpired))
	current, err := model.GetRemoteTunnelLease(ctx, fixture.db, lease.LeaseId, "")
	require.NoError(t, err)
	assert.NotZero(t, current.RevokedAt)
	_, err = fixture.service.Operate(ctx, actor, "renew", lease.LeaseId, remoteTunnelRequest("after-revoke-renew"), false)
	assert.ErrorIs(t, err, model.ErrRemoteTunnelExpired)
	assert.Equal(t, true, remoteTunnelPlugin(t, fixture.service.InternalHandler(), "Login", remoteTunnelLogin(lease, device))["reject"])
	require.NoError(t, fixture.db.Migrator().DropTable(&model.RemoteTunnelDevice{}))
	_, err = fixture.service.Operate(ctx, actor, "create", "", remoteTunnelRequest("storage-failure-key"), false)
	require.Error(t, err)
	assert.Equal(t, true, remoteTunnelPlugin(t, fixture.service.InternalHandler(), "Login", remoteTunnelLogin(lease, device))["reject"])
}
