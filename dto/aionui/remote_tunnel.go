package aionui

type RemoteTunnelRequest struct {
	Environment    string `json:"environment"`
	InstanceId     string `json:"instanceId"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type RemoteTunnelConfigResponse struct {
	Enabled           bool   `json:"enabled"`
	Environment       string `json:"environment,omitempty"`
	Domain            string `json:"domain,omitempty"`
	ServerAddr        string `json:"serverAddr,omitempty"`
	ServerPort        int    `json:"serverPort,omitempty"`
	Transport         string `json:"transport,omitempty"`
	LeaseTTLSeconds   int    `json:"leaseTTLSeconds,omitempty"`
	RenewAfterSeconds int    `json:"renewAfterSeconds,omitempty"`
}

type RemoteTunnelLeaseResponse struct {
	LeaseId           string `json:"leaseId"`
	PublicURL         string `json:"publicUrl"`
	Subdomain         string `json:"subdomain"`
	ProxyName         string `json:"proxyName"`
	ServerAddr        string `json:"serverAddr"`
	ServerPort        int    `json:"serverPort"`
	Transport         string `json:"transport"`
	Credential        string `json:"credential"`
	ExpiresAt         string `json:"expiresAt"`
	RenewAfterSeconds int    `json:"renewAfterSeconds"`
}
