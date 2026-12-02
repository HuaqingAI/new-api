package aionui

import (
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const (
	RemoteTunnelLeaseTTL   = 120
	RemoteTunnelRenewAfter = 30
)

var (
	remoteTunnelLabel      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	remoteTunnelIdentifier = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
)

type RemoteTunnelConfig struct {
	Enabled             bool
	Environment         string
	Domain              string
	ServerAddr          string
	ServerPort          int
	Issuer              string
	Audience            string
	KeyId               string
	PrivateKey          *rsa.PrivateKey
	VerificationKeys    map[string]*rsa.PublicKey
	InternalAddr        string
	InternalTLSCertFile string
	InternalTLSKeyFile  string
	SecurityGeneration  int64
	AllowedUsers        map[int]bool
}

// LoadRemoteTunnelConfig fails closed when an enabled deployment is incomplete.
// Signing keys are independent of dashboard sessions and never leave new-api.
func LoadRemoteTunnelConfig() (RemoteTunnelConfig, error) {
	config := RemoteTunnelConfig{}
	enabled := strings.TrimSpace(os.Getenv("HQBUDDY_REMOTE_TUNNEL_ENABLED"))
	if enabled == "" || enabled == "false" || enabled == "0" {
		return config, nil
	}
	if enabled != "true" && enabled != "1" {
		return config, errors.New("invalid remote tunnel enabled setting")
	}
	config.Enabled = true
	config.Environment = remoteTunnelEnv("ENVIRONMENT", "remote-test")
	config.Domain = remoteTunnelEnv("DOMAIN", "remote.huaqing.run")
	config.ServerAddr = remoteTunnelEnv("SERVER_ADDR", "tunnel."+config.Domain)
	config.Issuer = remoteTunnelEnv("ISSUER", "")
	config.Audience = remoteTunnelEnv("AUDIENCE", "aionui-frp-test")
	config.KeyId = remoteTunnelEnv("KEY_ID", "")
	config.InternalAddr = remoteTunnelEnv("INTERNAL_ADDR", "0.0.0.0:3002")
	config.InternalTLSCertFile = remoteTunnelEnv("INTERNAL_TLS_CERT_FILE", "")
	config.InternalTLSKeyFile = remoteTunnelEnv("INTERNAL_TLS_KEY_FILE", "")
	var err error
	config.ServerPort, err = strconv.Atoi(remoteTunnelEnv("SERVER_PORT", "443"))
	if err != nil {
		return config, errors.New("invalid remote tunnel port")
	}
	config.SecurityGeneration, err = strconv.ParseInt(remoteTunnelEnv("SECURITY_GENERATION", "1"), 10, 64)
	if err != nil {
		return config, errors.New("invalid remote tunnel security generation")
	}
	keyPEM, err := os.ReadFile(remoteTunnelEnv("SIGNING_KEY_FILE", ""))
	if err != nil {
		return config, errors.New("remote tunnel signing key is unavailable")
	}
	if len(keyPEM) > 64*1024 {
		return config, errors.New("remote tunnel signing key is invalid")
	}
	block, rest := pem.Decode(keyPEM)
	if block == nil || len(strings.TrimSpace(string(rest))) != 0 {
		return config, errors.New("remote tunnel signing key is invalid")
	}
	if block.Type == "RSA PRIVATE KEY" {
		config.PrivateKey, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	} else if block.Type == "PRIVATE KEY" {
		var parsed any
		parsed, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		config.PrivateKey, _ = parsed.(*rsa.PrivateKey)
	} else {
		err = errors.New("unsupported signing key")
	}
	if err != nil || config.PrivateKey == nil {
		return config, errors.New("remote tunnel signing key is invalid")
	}
	config.VerificationKeys = map[string]*rsa.PublicKey{config.KeyId: &config.PrivateKey.PublicKey}
	if keySetFile := remoteTunnelEnv("VERIFICATION_KEYS_FILE", ""); keySetFile != "" {
		data, readErr := os.ReadFile(keySetFile)
		if readErr != nil || len(data) > 64*1024 {
			return config, errors.New("remote tunnel verification keys are unavailable")
		}
		var keySet struct {
			Keys []struct{ Kty, Use, Alg, Kid, N, E, D, P, Q string }
		}
		if common.Unmarshal(data, &keySet) != nil || len(keySet.Keys) > 8 {
			return config, errors.New("remote tunnel verification keys are invalid")
		}
		for _, key := range keySet.Keys {
			modulus, modErr := base64.RawURLEncoding.DecodeString(key.N)
			exponent, expErr := base64.RawURLEncoding.DecodeString(key.E)
			if key.Kty != "RSA" || key.Alg != "RS256" || key.Use != "sig" || !remoteTunnelIdentifier.MatchString(key.Kid) ||
				key.D != "" || key.P != "" || key.Q != "" || modErr != nil || expErr != nil || len(exponent) < 1 || len(exponent) > 4 {
				return config, errors.New("remote tunnel verification keys are invalid")
			}
			e := new(big.Int).SetBytes(exponent).Int64()
			public := &rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: int(e)}
			if public.N.BitLen() < 2048 || public.N.BitLen() > 8192 || e < 3 || e%2 == 0 {
				return config, errors.New("remote tunnel verification keys are invalid")
			}
			if previous, exists := config.VerificationKeys[key.Kid]; exists && (previous.N.Cmp(public.N) != 0 || previous.E != public.E) {
				return config, errors.New("remote tunnel verification key identifiers must be unique")
			}
			config.VerificationKeys[key.Kid] = public
		}
	}
	if users := remoteTunnelEnv("ALLOWED_USER_IDS", ""); users != "" {
		config.AllowedUsers = map[int]bool{}
		for part := range strings.SplitSeq(users, ",") {
			id, parseErr := strconv.Atoi(strings.TrimSpace(part))
			if parseErr != nil || id <= 0 {
				return config, errors.New("invalid remote tunnel allowed users")
			}
			config.AllowedUsers[id] = true
		}
	}
	if err := config.Validate(); err != nil {
		return config, err
	}
	if config.InternalTLSCertFile == "" || config.InternalTLSKeyFile == "" {
		return config, errors.New("remote tunnel internal TLS is required")
	}
	if _, err := tls.LoadX509KeyPair(config.InternalTLSCertFile, config.InternalTLSKeyFile); err != nil {
		return config, errors.New("remote tunnel internal TLS is invalid")
	}
	return config, nil
}

func remoteTunnelEnv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv("AIONUI_REMOTE_TUNNEL_" + key)); value != "" {
		return value
	}
	return fallback
}

func (config RemoteTunnelConfig) Validate() error {
	if !config.Enabled {
		return nil
	}
	issuer, err := url.Parse(config.Issuer)
	if err != nil || issuer.Scheme != "https" || issuer.Hostname() == "" || issuer.User != nil ||
		issuer.RawQuery != "" || issuer.Fragment != "" || (issuer.Port() != "" && issuer.Port() != "443") || strings.HasSuffix(config.Issuer, "/") ||
		issuer.Path != "/api/aionui/frp/oidc" {
		return errors.New("remote tunnel issuer must be a fixed HTTPS OIDC URL")
	}
	if !remoteTunnelLabel.MatchString(config.Environment) || len(config.Environment) > 32 ||
		!validRemoteTunnelDomain(config.Domain) || !validRemoteTunnelDomain(config.ServerAddr) ||
		config.ServerAddr != "tunnel."+config.Domain || config.ServerPort != 443 ||
		!remoteTunnelIdentifier.MatchString(config.KeyId) || config.Audience == "" || len(config.Audience) > 128 ||
		config.SecurityGeneration <= 0 || config.PrivateKey == nil || config.PrivateKey.N.BitLen() < 2048 {
		return errors.New("remote tunnel configuration is invalid")
	}
	if err := config.PrivateKey.Validate(); err != nil {
		return errors.New("remote tunnel signing key is invalid")
	}
	if config.VerificationKeys != nil {
		current := config.VerificationKeys[config.KeyId]
		if current == nil || current.N == nil || current.N.Cmp(config.PrivateKey.N) != 0 || current.E != config.PrivateKey.E || len(config.VerificationKeys) > 9 {
			return errors.New("remote tunnel verification keys are invalid")
		}
		for id, key := range config.VerificationKeys {
			if !remoteTunnelIdentifier.MatchString(id) || key == nil || key.N == nil || key.N.BitLen() < 2048 || key.N.BitLen() > 8192 || key.E < 3 || key.E%2 == 0 {
				return errors.New("remote tunnel verification keys are invalid")
			}
		}
	}
	_, port, err := net.SplitHostPort(config.InternalAddr)
	portNumber, portError := strconv.Atoi(port)
	if err != nil || portError != nil || portNumber < 1 || portNumber > 65535 || port == "3000" || (os.Getenv("PORT") != "" && port == os.Getenv("PORT")) {
		return errors.New("remote tunnel internal address must use a separate listener")
	}
	return nil
}

func validRemoteTunnelDomain(value string) bool {
	if value != strings.ToLower(value) || len(value) > 253 || !strings.Contains(value, ".") {
		return false
	}
	for part := range strings.SplitSeq(value, ".") {
		if !remoteTunnelLabel.MatchString(part) {
			return false
		}
	}
	return true
}
