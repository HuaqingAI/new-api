package aionui

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoaionui "github.com/QuantumNous/new-api/dto/aionui"
	"github.com/QuantumNous/new-api/model"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

var (
	ErrRemoteTunnelDisabled     = errors.New("remote tunnel access is disabled")
	ErrRemoteTunnelRequest      = errors.New("remote tunnel request is invalid")
	ErrRemoteTunnelUnauthorized = errors.New("remote tunnel authorization failed")
	defaultRemoteTunnel         atomic.Pointer[RemoteTunnelService]
)

type RemoteTunnelService struct {
	db     *gorm.DB
	config RemoteTunnelConfig
	now    func() time.Time
}

type RemoteTunnelServiceOptions struct{ Now func() time.Time }

type RemoteTunnelClaims struct {
	jwt.RegisteredClaims
	Environment        string `json:"environment"`
	UserId             int    `json:"user_id"`
	DeviceId           string `json:"device_id"`
	InstanceId         string `json:"instance_id"`
	LeaseId            string `json:"lease_id"`
	Subdomain          string `json:"subdomain"`
	ProxyName          string `json:"proxy_name"`
	SecurityGeneration int64  `json:"security_generation"`
}

func NewRemoteTunnelService(db *gorm.DB, config RemoteTunnelConfig, options ...RemoteTunnelServiceOptions) (*RemoteTunnelService, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if config.Enabled && db == nil {
		return nil, errors.New("remote tunnel storage unavailable")
	}
	if config.Enabled && config.VerificationKeys == nil {
		config.VerificationKeys = map[string]*rsa.PublicKey{config.KeyId: &config.PrivateKey.PublicKey}
	}
	if config.VerificationKeys != nil {
		keys := make(map[string]*rsa.PublicKey, len(config.VerificationKeys))
		for id, key := range config.VerificationKeys {
			keys[id] = key
		}
		config.VerificationKeys = keys
	}
	if config.AllowedUsers != nil {
		users := make(map[int]bool, len(config.AllowedUsers))
		for id, allowed := range config.AllowedUsers {
			users[id] = allowed
		}
		config.AllowedUsers = users
	}
	service := &RemoteTunnelService{db: db, config: config, now: time.Now}
	if len(options) > 0 && options[0].Now != nil {
		service.now = options[0].Now
	}
	return service, nil
}

// ConfigureRemoteTunnelService publishes one immutable configuration shared by
// public handlers and the independent private listener in this process.
func ConfigureRemoteTunnelService(service *RemoteTunnelService) { defaultRemoteTunnel.Store(service) }

func DefaultRemoteTunnelService() *RemoteTunnelService {
	if service := defaultRemoteTunnel.Load(); service != nil {
		return service
	}
	return &RemoteTunnelService{config: RemoteTunnelConfig{}, now: time.Now}
}

func (service *RemoteTunnelService) ConfigResponse() dtoaionui.RemoteTunnelConfigResponse {
	if !service.config.Enabled {
		return dtoaionui.RemoteTunnelConfigResponse{Enabled: false}
	}
	return dtoaionui.RemoteTunnelConfigResponse{Enabled: true, Environment: service.config.Environment,
		Domain: service.config.Domain, ServerAddr: service.config.ServerAddr, ServerPort: service.config.ServerPort,
		Transport: "tcp", LeaseTTLSeconds: RemoteTunnelLeaseTTL, RenewAfterSeconds: RemoteTunnelRenewAfter}
}

func remoteTunnelHash(values ...string) string {
	encoded, _ := common.Marshal(values)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func remoteTunnelRandom(bytes int) (string, error) {
	value := make([]byte, bytes)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(value)), nil
}

func (service *RemoteTunnelService) Operate(ctx context.Context, actor DesktopTokenClaims, action, leaseID string, request dtoaionui.RemoteTunnelRequest, admin bool) (dtoaionui.RemoteTunnelLeaseResponse, error) {
	if !service.config.Enabled {
		return dtoaionui.RemoteTunnelLeaseResponse{}, ErrRemoteTunnelDisabled
	}
	if service.db == nil {
		return dtoaionui.RemoteTunnelLeaseResponse{}, errors.New("remote tunnel storage unavailable")
	}
	if request.Environment != service.config.Environment || !remoteTunnelIdentifier.MatchString(request.InstanceId) ||
		!remoteTunnelIdentifier.MatchString(request.IdempotencyKey) || actor.UserId <= 0 || actor.DeviceId == "" || len(actor.DeviceId) > 128 ||
		(action != "create" && !remoteTunnelIdentifier.MatchString(leaseID)) || (admin && action != "revoke") {
		return dtoaionui.RemoteTunnelLeaseResponse{}, ErrRemoteTunnelRequest
	}
	if len(service.config.AllowedUsers) > 0 && !service.config.AllowedUsers[actor.UserId] && !admin {
		return dtoaionui.RemoteTunnelLeaseResponse{}, ErrRemoteTunnelUnauthorized
	}
	newLease, err := remoteTunnelRandom(20)
	if err != nil {
		return dtoaionui.RemoteTunnelLeaseResponse{}, err
	}
	newRun, err := remoteTunnelRandom(20)
	if err != nil {
		return dtoaionui.RemoteTunnelLeaseResponse{}, err
	}
	domainID, err := remoteTunnelRandom(16)
	if err != nil {
		return dtoaionui.RemoteTunnelLeaseResponse{}, err
	}
	scope := remoteTunnelHash(service.config.Environment, service.config.Issuer, strconv.Itoa(actor.UserId), actor.DeviceId)
	requestHash := remoteTunnelHash(request.Environment, request.InstanceId, action, leaseID)
	now := service.now().UTC().Truncate(time.Second)
	mutation := model.RemoteTunnelMutation{Action: action, Environment: request.Environment, IssuerHash: remoteTunnelHash(service.config.Issuer),
		ScopeHash: scope, OperationHash: remoteTunnelHash(scope, request.IdempotencyKey), RequestHash: requestHash,
		UserId: actor.UserId, DeviceId: actor.DeviceId, InstanceId: request.InstanceId, LeaseId: leaseID,
		NewLeaseId: newLease, NewRunId: newRun, NewSubdomain: "d-" + domainID, SecurityGeneration: service.config.SecurityGeneration,
		Now: now.Unix(), ExpiresAt: now.Add(RemoteTunnelLeaseTTL * time.Second).Unix(), UserLimit: 3, GlobalLimit: 200, Admin: admin}
	device, err := model.MutateRemoteTunnel(ctx, service.db, mutation)
	if err != nil {
		return dtoaionui.RemoteTunnelLeaseResponse{}, err
	}
	response := dtoaionui.RemoteTunnelLeaseResponse{LeaseId: device.LeaseId, PublicURL: "https://" + device.Subdomain + "." + service.config.Domain,
		Subdomain: device.Subdomain, ProxyName: "webui-" + device.LeaseId, ServerAddr: service.config.ServerAddr, ServerPort: service.config.ServerPort,
		Transport: "tcp", ExpiresAt: time.Unix(device.ExpiresAt, 0).UTC().Format(time.RFC3339), RenewAfterSeconds: RemoteTunnelRenewAfter}
	if action == "revoke" {
		return response, nil
	}
	tokenID, err := remoteTunnelRandom(16)
	if err != nil {
		return response, err
	}
	claims := RemoteTunnelClaims{RegisteredClaims: jwt.RegisteredClaims{Issuer: service.config.Issuer, Subject: "lease:" + device.LeaseId,
		Audience: jwt.ClaimStrings{service.config.Audience}, ExpiresAt: jwt.NewNumericDate(time.Unix(device.ExpiresAt, 0)),
		NotBefore: jwt.NewNumericDate(now), IssuedAt: jwt.NewNumericDate(now), ID: tokenID},
		Environment: device.Environment, UserId: device.UserId, DeviceId: device.DeviceId, InstanceId: device.InstanceId,
		LeaseId: device.LeaseId, Subdomain: device.Subdomain, ProxyName: response.ProxyName, SecurityGeneration: device.SecurityGeneration}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = service.config.KeyId
	response.Credential, err = token.SignedString(service.config.PrivateKey)
	return response, err
}

func (service *RemoteTunnelService) Discovery() map[string]any {
	return map[string]any{"issuer": service.config.Issuer, "jwks_uri": service.config.Issuer + "/jwks",
		"id_token_signing_alg_values_supported": []string{"RS256"}, "subject_types_supported": []string{"public"},
		"response_types_supported": []string{}}
}

func (service *RemoteTunnelService) JWKS() map[string]any {
	if !service.config.Enabled || service.config.PrivateKey == nil {
		return map[string]any{"keys": []any{}}
	}
	ids := make([]string, 0, len(service.config.VerificationKeys))
	for id := range service.config.VerificationKeys {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	keys := make([]any, 0, len(ids))
	for _, id := range ids {
		public := service.config.VerificationKeys[id]
		keys = append(keys, map[string]any{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": id,
			"n": base64.RawURLEncoding.EncodeToString(public.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(public.E)).Bytes())})
	}
	return map[string]any{"keys": keys}
}
