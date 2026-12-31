package enterprise

import (
	"context"
	"errors"
)

const (
	HoseBaseURL                 = "https://dd2.hosecloud.com"
	HoseCorporationID           = "ID_3DoNYd9Z1T0"
	HoseSpecificationOriginalID = "ID01XelI9CiejJ"
	HoseSpecificationName       = "华青助手（HTH）额度申请"
)

var (
	ErrHoseNotConfigured   = errors.New("Hose integration is not configured")
	ErrHoseInvalidIdentity = errors.New("Hose employee identity could not be verified")
	ErrHoseScopeMismatch   = errors.New("Hose document does not belong to the current employee")
	ErrHoseUnavailable     = errors.New("Hose service is unavailable")
	ErrHoseInvalidResponse = errors.New("Hose returned an invalid response")
	ErrHoseTemplateInvalid = errors.New("Hose quota request template is not ready")
	ErrHoseRejected        = errors.New("Hose rejected the quota request")
	ErrHoseNotFound        = errors.New("Hose document was not found")
	ErrHoseUncertain       = errors.New("Hose request result needs verification")
)

// HoseError contains only safe classifications. Never retain upstream request
// URLs, response bodies, or errors which may contain application/session tokens.
type HoseError struct {
	Code      string
	FlowID    string
	Uncertain bool
	cause     error
}

func (e *HoseError) Error() string {
	if e == nil || e.cause == nil {
		return ErrHoseUnavailable.Error()
	}
	if e.Code == "HOSE_TEMPLATE_ZERO_UNSUPPORTED" {
		return "Hose template does not allow a zero remaining balance"
	}
	return e.cause.Error()
}

func (e *HoseError) Unwrap() error { return e.cause }

type HoseStaff struct {
	ID                string   `json:"id"`
	UserID            string   `json:"-"`
	DingTalkCorpID    string   `json:"-"`
	Name              string   `json:"name"`
	DefaultDepartment string   `json:"-"`
	Departments       []string `json:"-"`
	Active            bool     `json:"-"`
}

type HoseFlow struct {
	ID                 string `json:"id"`
	Code               string `json:"code"`
	OuterCode          string `json:"outer_code,omitempty"`
	Title              string `json:"title"`
	CorporationID      string `json:"-"`
	State              string `json:"state"`
	SpecificationID    string `json:"specification_id"`
	OwnerID            string `json:"-"`
	SubmitterID        string `json:"-"`
	RequestReason      string `json:"request_reason"`
	RequestedAmountUSD string `json:"requested_amount_usd"`
	UsedAmountUSD      string `json:"used_amount_usd"`
	RemainingAmountUSD string `json:"remaining_amount_usd"`
	Currency           string `json:"currency"`
	Active             bool   `json:"active"`
	Ready              bool   `json:"ready"`
	Selectable         bool   `json:"selectable"`
	UnavailableReason  string `json:"unavailable_reason,omitempty"`
	CreatedAt          int64  `json:"created_at"`
	UpdatedAt          int64  `json:"updated_at"`
	SubmittedAt        int64  `json:"submitted_at"`
	VerifiedAt         int64  `json:"verified_at"`
}

type HoseListInput struct {
	Start int
	Count int
	State string
}

type HoseFlowPage struct {
	Items   []HoseFlow `json:"items"`
	Total   int        `json:"total"`
	HasMore bool       `json:"has_more"`
}

type HoseCreateInput struct {
	OuterCode          string
	Title              string
	RequestReason      string
	RequestedAmountUSD string
	UsedAmountUSD      string
	RemainingAmountUSD string
}

// HoseAPI is called only after the host validates its authenticated employee
// and tenant. GetFlow requires an ID obtained from that employee's own list or
// this operation's creation result, not an arbitrary client-supplied ID.
type HoseAPI interface {
	ResolveStaff(context.Context, string, string) (HoseStaff, error)
	ValidateTemplate(context.Context, HoseStaff) error
	ListFlows(context.Context, HoseStaff, HoseListInput) (HoseFlowPage, error)
	GetFlow(context.Context, HoseStaff, string) (HoseFlow, error)
	CreateAndSubmit(context.Context, HoseStaff, HoseCreateInput) (HoseFlow, error)
}
