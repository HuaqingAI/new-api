package enterprise

// QuotaRequestHoseLink is written with an already verified, submitted Hose
// document and a real local quota request in the same transaction. It is never
// used as a reservation or a resumable operation record.
type QuotaRequestHoseLink struct {
	Id                   int    `json:"id" gorm:"primaryKey"`
	QuotaRequestId       int    `json:"quota_request_id" gorm:"not null;uniqueIndex:uq_ent_quota_hose_request"`
	TenantId             int    `json:"tenant_id" gorm:"not null;index:idx_ent_quota_hose_tenant_user,priority:1"`
	RequesterUserId      int    `json:"requester_user_id" gorm:"not null;index:idx_ent_quota_hose_tenant_user,priority:2"`
	HoseCorpId           string `json:"-" gorm:"type:varchar(128);not null"`
	HoseFlowId           string `json:"flow_id" gorm:"type:varchar(128);not null"`
	HoseFlowKey          string `json:"-" gorm:"type:char(64);not null;uniqueIndex:uq_ent_quota_hose_flow"`
	HoseCode             string `json:"code" gorm:"type:varchar(128);not null"`
	HoseMode             string `json:"mode" gorm:"type:varchar(16);not null"`
	HoseStaffId          string `json:"-" gorm:"type:varchar(128);not null"`
	SpecificationId      string `json:"-" gorm:"type:varchar(256);not null"`
	RequestedQuota       int64  `json:"requested_quota" gorm:"type:bigint;not null"`
	RequestedUSD         string `json:"requested_amount_usd" gorm:"type:varchar(40);not null"`
	OuterCode            string `json:"-" gorm:"type:varchar(128);not null"`
	WalletSnapshot       string `json:"-" gorm:"type:text;not null"`
	RemoteSnapshot       string `json:"-" gorm:"type:text;not null"`
	RemoteState          string `json:"state" gorm:"type:varchar(32);not null"`
	VerifiedAt           int64  `json:"verified_at" gorm:"type:bigint;not null"`
	ConfigurationVersion string `json:"-" gorm:"type:varchar(64);not null"`
	CreatedAt            int64  `json:"created_at" gorm:"type:bigint;not null"`
	UpdatedAt            int64  `json:"updated_at" gorm:"type:bigint;not null"`
}

func (QuotaRequestHoseLink) TableName() string { return "enterprise_quota_request_hose_links" }
