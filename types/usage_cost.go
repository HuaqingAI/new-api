package types

// UsageCostAmounts describes reporting costs; none of these values change a
// user's wallet or the quota charged for a request. Amounts are USD decimals.
type UsageCostAmounts struct {
	CostUSD             *string  `json:"cost_usd"`
	MeteredCostUSD      *string  `json:"metered_cost_usd"`
	SubscriptionCostUSD *string  `json:"subscription_cost_usd"`
	KnownCostUSD        string   `json:"known_cost_usd"`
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
}
