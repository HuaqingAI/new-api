package enterprise

// UsageCostQueryContext is a short-lived report snapshot shared by application
// nodes. It freezes the denominator while a department tree is being expanded.
type UsageCostQueryContext struct {
	ID        string `gorm:"type:varchar(64);primaryKey"`
	UserID    int    `gorm:"not null"`
	TenantID  int    `gorm:"not null"`
	From      int64  `gorm:"column:range_from;type:bigint;not null"`
	To        int64  `gorm:"column:range_to;type:bigint;not null"`
	ExpiresAt int64  `gorm:"type:bigint;not null;index"`
	// Let each GORM dialector choose its unbounded string type. In particular,
	// MySQL needs longtext rather than a 64 KiB TEXT for a large department tree.
	Data string
}
