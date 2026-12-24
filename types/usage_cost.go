package types

// UsageCostAmounts describes reporting costs; none of these values change a
// user's wallet or the quota charged for a request. Costs are USD decimals;
// BudgetConsumedQuota is an exact integer in raw quota units.
type UsageCostAmounts struct {
	BudgetConsumedQuota *string  `json:"budget_consumed_quota"`
	CostUSD             *string  `json:"cost_usd"`
	MeteredCostUSD      *string  `json:"metered_cost_usd"`
	SubscriptionCostUSD *string  `json:"subscription_cost_usd"`
	KnownCostUSD        *string  `json:"known_cost_usd"`
	CostStatus          string   `json:"cost_status"`
	CostReasonCodes     []string `json:"cost_reason_codes"`
}

type UsageCostContext struct {
	ID                         string  `json:"id"`
	AsOf                       int64   `json:"as_of"`
	ExpiresAt                  int64   `json:"expires_at"`
	Timezone                   string  `json:"timezone"`
	AlgorithmVersion           string  `json:"algorithm_version"`
	AllocationBasis            string  `json:"allocation_basis"`
	DepartmentAttribution      string  `json:"department_attribution"`
	CoverageStatus             string  `json:"coverage_status"`
	IncludesPartialDay         bool    `json:"includes_partial_day"`
	Currency                   string  `json:"currency"`
	IdleCostUSD                *string `json:"idle_cost_usd,omitempty"`
	UnassignedCostUSD          *string `json:"unassigned_cost_usd,omitempty"`
	AccruedSubscriptionCostUSD *string `json:"accrued_subscription_cost_usd,omitempty"`
	CostReadMode               string  `json:"cost_read_mode,omitempty"`
	CostRevision               int64   `json:"cost_revision,string,omitempty"`
	ReadinessToken             string  `json:"readiness_token,omitempty"`
}

// UsageCostCoverage describes materialization readiness, independently of the
// financial quality of an otherwise complete cost calculation.
type UsageCostCoverage struct {
	State                  string   `json:"state"`
	FactVersion            string   `json:"fact_version"`
	RequestedFrom          int64    `json:"requested_from"`
	RequestedTo            int64    `json:"requested_to"`
	TargetThrough          int64    `json:"target_through"`
	RequiredHours          int64    `json:"required_hours"`
	ReadyHours             int64    `json:"ready_hours"`
	PendingHours           int64    `json:"pending_hours"`
	BuildingHours          int64    `json:"building_hours"`
	DirtyHours             int64    `json:"dirty_hours"`
	SkippedHours           int64    `json:"skipped_hours"`
	FailedHours            int64    `json:"failed_hours"`
	ContinuousReadyThrough int64    `json:"continuous_ready_through"`
	CoverageRevision       int64    `json:"coverage_revision,string"`
	CostRevision           int64    `json:"cost_revision,string"`
	ReadinessToken         string   `json:"readiness_token"`
	SchedulerState         string   `json:"scheduler_state"`
	HasSkipped             bool     `json:"has_skipped"`
	RetryAfterSeconds      *int     `json:"retry_after_seconds"`
	ReasonCodes            []string `json:"reason_codes"`
	UpdatedAt              int64    `json:"updated_at"`
}

type UsageCostCalculation struct {
	State       string   `json:"state"`
	Retryable   bool     `json:"retryable"`
	ReasonCodes []string `json:"reason_codes"`
}
