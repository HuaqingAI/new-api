package enterprise

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const QuotaRequestReasonMaxLength = 300

var (
	hoseUSDPattern         = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,10})(?:\.[0-9]{1,2})?$`)
	hoseIdempotencyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,95}$`)
)

// QuotaRequestHoseFailure never carries a raw upstream error or credential.
type QuotaRequestHoseFailure struct {
	Code               string
	FlowID             string
	HoseCode           string
	RequireManualCheck bool
}

func QuotaRequestHoseError(code string) *QuotaRequestHoseFailure {
	return &QuotaRequestHoseFailure{Code: code}
}

func (e *QuotaRequestHoseFailure) Error() string { return QuotaRequestHoseMessage(e.Code) }

func QuotaRequestHoseMessage(code string) string {
	switch code {
	case "HOSE_DINGTALK_LOGIN_REQUIRED":
		return "Sign in with DingTalk to submit a quota request"
	case "HOSE_IDENTITY_UNAVAILABLE", "HOSE_IDENTITY_MISMATCH":
		return "Your DingTalk employee identity could not be verified"
	case "QUOTA_REQUEST_REASON_REQUIRED":
		return "A quota request reason is required"
	case "QUOTA_REQUEST_REASON_TOO_LONG":
		return "The quota request reason must be 300 characters or fewer"
	case "QUOTA_REQUEST_AMOUNT_INVALID":
		return "Enter a valid USD amount with at most two decimal places"
	case "QUOTA_REQUEST_HOSE_MODE_REQUIRED":
		return "Choose whether you have already applied in Hose"
	case "IDEMPOTENCY_CONFLICT":
		return "This request key has already been used for a different application"
	case "HOSE_FLOW_ALREADY_LINKED":
		return "This Hose document is already linked to a quota request"
	case "HOSE_FLOW_NOT_ELIGIBLE", "HOSE_FLOW_CHANGED":
		return "This Hose document cannot be linked; refresh and select an eligible document"
	case "HOSE_AMOUNT_MISMATCH":
		return "The requested amount must match the Hose document"
	case "HOSE_REASON_MISMATCH":
		return "The request reason must match the Hose document"
	case "HOSE_TEMPLATE_INCOMPATIBLE":
		return "The Hose template must allow the actual wallet balance, including zero"
	case "WALLET_BALANCE_NOT_FINITE":
		return "Your wallet balance cannot be represented in this application"
	case "HOSE_SUBMISSION_UNCONFIRMED":
		return "The Hose submission result is uncertain; check your Hose documents before applying again"
	case "QUOTA_REQUEST_LOCAL_SAVE_FAILED":
		return "Hose submission succeeded but the local request could not be saved; select the existing Hose document to continue"
	case "HOSE_NOT_CONFIGURED":
		return "Hose integration is not configured"
	case "HOSE_SUBMISSION_REJECTED":
		return "Hose rejected the quota request"
	case "HOSE_CURSOR_INVALID":
		return "The Hose document page has expired; refresh the list"
	default:
		return "Hose service is unavailable; try again later"
	}
}

type QuotaRequestHoseSummary struct {
	FlowID             string `json:"flow_id"`
	Code               string `json:"code"`
	State              string `json:"state"`
	Mode               string `json:"mode"`
	RequestedAmountUSD string `json:"requested_amount_usd"`
	VerifiedAt         int64  `json:"verified_at"`
}

type HoseQuotaRequestInput struct {
	Identity           model.AuthSessionIdentity
	TenantID           int
	DepartmentID       int
	DepartmentBudgetID int
	BudgetMode         string
	RequestedAmountUSD string
	RequestedQuota     *int64
	RequestReason      string
	IdempotencyKey     string
	Mode               string
	FlowID             string
}

type HoseQuotaRequestResult struct {
	Item QuotaRequestItem
	Link QuotaRequestHoseSummary
}

type HoseWalletSnapshot struct {
	Scope              string `json:"scope"`
	UsedQuota          int64  `json:"used_quota"`
	RemainingQuota     int64  `json:"remaining_quota"`
	UsedAmountUSD      string `json:"used_amount_usd"`
	RemainingAmountUSD string `json:"remaining_amount_usd"`
	QuotaPerUnit       string `json:"quota_per_unit"`
	ObservedAt         int64  `json:"observed_at"`
	WalletIDs          []int  `json:"wallet_ids"`
}

type HoseQuotaContext struct {
	Enabled              bool   `json:"enabled"`
	CanSubmit            bool   `json:"can_submit"`
	IdentityStatus       string `json:"identity_status"`
	ApplicantDisplayName string `json:"applicant_display_name"`
	WalletScope          string `json:"wallet_scope"`
	UsedAmountUSD        string `json:"used_amount_usd"`
	RemainingAmountUSD   string `json:"remaining_amount_usd"`
	QuotaPerUnit         string `json:"quota_per_unit"`
	SnapshotAt           int64  `json:"snapshot_at"`
	ReasonMaxLength      int    `json:"reason_max_length"`
	BlockingCode         string `json:"blocking_code,omitempty"`
	Message              string `json:"message,omitempty"`
}

type HoseQuotaFlowItem struct {
	FlowID             string  `json:"flow_id"`
	Code               string  `json:"code"`
	Title              string  `json:"title"`
	State              string  `json:"state"`
	RequestedAmountUSD string  `json:"requested_amount_usd"`
	Currency           string  `json:"currency"`
	RequestReason      string  `json:"request_reason"`
	CreatedAt          int64   `json:"created_at"`
	SubmittedAt        int64   `json:"submitted_at"`
	Selectable         bool    `json:"selectable"`
	UnavailableCode    *string `json:"unavailable_code"`
	LinkedRequestID    *int    `json:"linked_request_id,omitempty"`
}

type HoseQuotaFlowPage struct {
	Items      []HoseQuotaFlowItem `json:"items"`
	HasMore    bool                `json:"has_more"`
	NextCursor *string             `json:"next_cursor"`
}

type HoseQuotaRequestService struct {
	db  *gorm.DB
	api HoseAPI
}

func NewHoseQuotaRequestService(db *gorm.DB, api HoseAPI) *HoseQuotaRequestService {
	if db == nil {
		db = model.DB
	}
	return &HoseQuotaRequestService{db: db, api: api}
}

// applicant is re-read before external writes and inside the final transaction;
// authentication of the request alone cannot authorize a stale binding.
func (s *HoseQuotaRequestService) applicant(ctx context.Context, identity model.AuthSessionIdentity, tenantID int) (entmodel.DingTalkIdentity, error) {
	if identity.UserID <= 0 || identity.SessionID == "" || identity.UserAuthVersion <= 0 || identity.SessionVersion <= 0 || tenantID < 0 {
		return entmodel.DingTalkIdentity{}, QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED")
	}
	var session model.UserSession
	if err := s.db.WithContext(ctx).Where("sid = ? AND user_id = ? AND status = ? AND revoked_at = 0 AND expires_at > ? AND version = ? AND user_auth_version = ? AND login_method = ?", identity.SessionID, identity.UserID, model.UserSessionStatusActive, common.GetTimestamp(), identity.SessionVersion, identity.UserAuthVersion, "dingtalk").First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return entmodel.DingTalkIdentity{}, QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED")
		}
		return entmodel.DingTalkIdentity{}, err
	}
	var user model.User
	if err := s.db.WithContext(ctx).Select("id", "status", "auth_version").Where("id = ?", identity.UserID).First(&user).Error; err != nil {
		return entmodel.DingTalkIdentity{}, err
	}
	if user.Status != common.UserStatusEnabled || user.AuthVersion != identity.UserAuthVersion {
		return entmodel.DingTalkIdentity{}, QuotaRequestHoseError("HOSE_DINGTALK_LOGIN_REQUIRED")
	}
	var config entmodel.DingTalkConfig
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND login_enabled = ?", tenantID, true).First(&config).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return entmodel.DingTalkIdentity{}, QuotaRequestHoseError("HOSE_IDENTITY_UNAVAILABLE")
		}
		return entmodel.DingTalkIdentity{}, err
	}
	var binding entmodel.DingTalkIdentity
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND user_id = ? AND status = ?", tenantID, identity.UserID, DingTalkIdentityStatusActive).First(&binding).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return binding, QuotaRequestHoseError("HOSE_IDENTITY_UNAVAILABLE")
		}
		return binding, err
	}
	if config.CorpId == "" || binding.CorpId != config.CorpId || strings.TrimSpace(binding.ExternalUserId) == "" {
		return binding, QuotaRequestHoseError("HOSE_IDENTITY_MISMATCH")
	}
	if _, err := (&DingTalkOAuthService{db: s.db}).readLocalDingTalkMembershipSnapshot(tenantID, identity.UserID, binding.ExternalUserId); err != nil {
		return binding, QuotaRequestHoseError("HOSE_IDENTITY_UNAVAILABLE")
	}
	return binding, nil
}

func (s *HoseQuotaRequestService) resolveStaff(ctx context.Context, binding entmodel.DingTalkIdentity) (HoseStaff, error) {
	if s.api == nil {
		return HoseStaff{}, ErrHoseNotConfigured
	}
	staff, err := s.api.ResolveStaff(ctx, binding.ExternalUserId, binding.CorpId)
	if err != nil {
		return staff, err
	}
	if !staff.Active || staff.UserID != binding.ExternalUserId || staff.DingTalkCorpID != binding.CorpId || !strings.HasPrefix(staff.ID, HoseCorporationID+":") || staff.DefaultDepartment == "" || !slices.Contains(staff.Departments, staff.DefaultDepartment) {
		return staff, QuotaRequestHoseError("HOSE_IDENTITY_MISMATCH")
	}
	return staff, nil
}

func (s *HoseQuotaRequestService) WalletSnapshot(ctx context.Context, userID int) (HoseWalletSnapshot, error) {
	p := common.QuotaPerUnit
	if p <= 0 || math.IsNaN(p) || math.IsInf(p, 0) {
		return HoseWalletSnapshot{}, QuotaRequestHoseError("WALLET_BALANCE_NOT_FINITE")
	}
	pText := strconv.FormatFloat(p, 'f', -1, 64)
	pDecimal, err := decimal.NewFromString(pText)
	if err != nil {
		return HoseWalletSnapshot{}, QuotaRequestHoseError("WALLET_BALANCE_NOT_FINITE")
	}
	now := common.GetTimestamp()
	// One SELECT observes the base balance and all spendable wallets together.
	// Allocation/budget predicates exclude children awaiting the state-sync job.
	type row struct {
		UsedQuota   int64
		BaseQuota   int64
		WalletID    *int
		AmountTotal *int64
		AmountUsed  *int64
	}
	var rows []row
	err = s.db.WithContext(ctx).Table("users AS u").Select("u.used_quota, u.quota AS base_quota, w.id AS wallet_id, w.amount_total, w.amount_used").
		Joins("LEFT JOIN user_subscriptions AS w ON w.user_id = u.id AND w.status = ? AND (w.end_time = 0 OR w.end_time > ?) AND ((COALESCE(w.source_type, '') NOT IN ? AND COALESCE(w.source, '') NOT IN ?) OR EXISTS (SELECT 1 FROM enterprise_quota_allocations AS a JOIN enterprise_department_budgets AS b ON b.id = a.department_budget_id AND b.tenant_id = a.tenant_id WHERE a.id = w.source_allocation_id AND a.wallet_id = w.id AND a.target_user_id = u.id AND a.status = ? AND b.status = ? AND (b.expires_at = 0 OR b.expires_at > ?)))", "active", now, []string{model.SubscriptionSourceTypeEnterprise, model.SubscriptionSourceTypeEnterpriseV0}, []string{model.SubscriptionSourceTypeEnterprise, model.SubscriptionSourceTypeEnterpriseV0}, entmodel.QuotaAllocationStatusActive, entmodel.DepartmentBudgetStatusActive, now).
		Where("u.id = ? AND u.deleted_at IS NULL", userID).Scan(&rows).Error
	if err != nil {
		return HoseWalletSnapshot{}, err
	}
	if len(rows) == 0 || rows[0].UsedQuota < 0 || rows[0].BaseQuota < 0 {
		return HoseWalletSnapshot{}, QuotaRequestHoseError("WALLET_BALANCE_NOT_FINITE")
	}
	result := HoseWalletSnapshot{Scope: "user_wallet_total", UsedQuota: rows[0].UsedQuota, RemainingQuota: rows[0].BaseQuota, QuotaPerUnit: pText, ObservedAt: now, WalletIDs: []int{}}
	if result.UsedQuota > common.MaxWalletQuota || result.RemainingQuota > common.MaxWalletQuota {
		return result, QuotaRequestHoseError("WALLET_BALANCE_NOT_FINITE")
	}
	for _, row := range rows {
		if row.WalletID == nil {
			continue
		}
		if row.AmountTotal == nil || row.AmountUsed == nil || *row.AmountTotal <= 0 || *row.AmountUsed < 0 {
			return result, QuotaRequestHoseError("WALLET_BALANCE_NOT_FINITE")
		}
		available := max(*row.AmountTotal-*row.AmountUsed, 0)
		if available > common.MaxWalletQuota-result.RemainingQuota {
			return result, QuotaRequestHoseError("WALLET_BALANCE_NOT_FINITE")
		}
		result.RemainingQuota += available
		result.WalletIDs = append(result.WalletIDs, *row.WalletID)
	}
	result.UsedAmountUSD = decimal.NewFromInt(result.UsedQuota).DivRound(pDecimal, 2).StringFixed(2)
	result.RemainingAmountUSD = decimal.NewFromInt(result.RemainingQuota).DivRound(pDecimal, 2).StringFixed(2)
	return result, nil
}

func normalizeQuotaRequestReason(reason string) (string, error) {
	if !utf8.ValidString(reason) {
		return "", QuotaRequestHoseError("QUOTA_REQUEST_REASON_TOO_LONG")
	}
	reason = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(reason, "\r\n", "\n"), "\r", "\n"))
	if reason == "" {
		return "", QuotaRequestHoseError("QUOTA_REQUEST_REASON_REQUIRED")
	}
	if len(utf16.Encode([]rune(reason))) > QuotaRequestReasonMaxLength {
		return "", QuotaRequestHoseError("QUOTA_REQUEST_REASON_TOO_LONG")
	}
	return reason, nil
}

func normalizeHoseUSD(value string) (string, error) {
	if !hoseUSDPattern.MatchString(value) {
		return "", QuotaRequestHoseError("QUOTA_REQUEST_AMOUNT_INVALID")
	}
	amount, err := decimal.NewFromString(value)
	if err != nil || !amount.IsPositive() || amount.GreaterThan(decimal.NewFromInt(10_000_000_000)) {
		return "", QuotaRequestHoseError("QUOTA_REQUEST_AMOUNT_INVALID")
	}
	return amount.StringFixed(2), nil
}

func (s *HoseQuotaRequestService) validateLocal(input SubmitQuotaRequestInput) error {
	if input.DepartmentId <= 0 || input.DepartmentBudgetId <= 0 || input.RequestedQuota <= 0 {
		return ErrQuotaRequestInvalidInput
	}
	if input.BudgetMode != QuotaRequestBudgetModeDepartment && input.BudgetMode != QuotaRequestBudgetModePublic {
		return ErrQuotaRequestBudgetModeRequired
	}
	if err := NewQuotaRequestService(s.db).ensureRequesterContext(input); err != nil {
		return err
	}
	var budget entmodel.DepartmentBudget
	if err := s.db.Where("tenant_id = ? AND id = ?", input.TenantId, input.DepartmentBudgetId).First(&budget).Error; err != nil {
		return err
	}
	if budget.ExpiresAt > 0 && budget.ExpiresAt <= common.GetTimestamp() {
		return ErrQuotaAllocationBudgetInactive
	}
	if budget.Type == entmodel.DepartmentBudgetTypeSubscription {
		if budget.AllocatedTotal < 0 || budget.CycleQuota < budget.AllocatedTotal || input.RequestedQuota > budget.CycleQuota-budget.AllocatedTotal {
			return newQuotaAllocationBudgetError(ErrQuotaAllocationSubscriptionCycleAllocatedExceeded)
		}
	} else if input.RequestedQuota > budget.Remaining {
		return newQuotaAllocationBudgetError(ErrQuotaAllocationBalanceRemainingInsufficient)
	}
	return nil
}

func (s *HoseQuotaRequestService) successfulReplay(input SubmitQuotaRequestInput) (HoseQuotaRequestResult, bool, error) {
	var record entmodel.QuotaRequest
	err := s.db.Where("tenant_id = ? AND requester_user_id = ? AND idempotency_key = ?", input.TenantId, input.RequesterUserId, input.IdempotencyKey).First(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return HoseQuotaRequestResult{}, false, nil
	}
	if err != nil {
		return HoseQuotaRequestResult{}, false, err
	}
	if record.RequestPayloadHash == "" || record.RequestPayloadHash != input.RequestPayloadHash {
		return HoseQuotaRequestResult{}, true, QuotaRequestHoseError("IDEMPOTENCY_CONFLICT")
	}
	item, err := NewQuotaRequestService(s.db).getByIDTx(s.db, record.Id)
	if err != nil {
		return HoseQuotaRequestResult{}, true, err
	}
	if item.HoseLink == nil {
		return HoseQuotaRequestResult{}, true, QuotaRequestHoseError("IDEMPOTENCY_CONFLICT")
	}
	return HoseQuotaRequestResult{Item: item, Link: *item.HoseLink}, true, nil
}

func (s *HoseQuotaRequestService) Submit(ctx context.Context, input HoseQuotaRequestInput) (HoseQuotaRequestResult, error) {
	binding, err := s.applicant(ctx, input.Identity, input.TenantID)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	reason, err := normalizeQuotaRequestReason(input.RequestReason)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	amount, err := normalizeHoseUSD(input.RequestedAmountUSD)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	key := strings.TrimSpace(input.IdempotencyKey)
	if !hoseIdempotencyPattern.MatchString(key) {
		return HoseQuotaRequestResult{}, ErrQuotaRequestInvalidInput
	}
	if (input.Mode != "create" && input.Mode != "existing") || (input.Mode == "create" && input.FlowID != "") || (input.Mode == "existing" && (input.FlowID == "" || len(input.FlowID) > 128)) {
		return HoseQuotaRequestResult{}, QuotaRequestHoseError("QUOTA_REQUEST_HOSE_MODE_REQUIRED")
	}
	intent := struct {
		Tenant, User, Department, Budget         int
		BudgetMode, Amount, Reason, Mode, FlowID string
	}{input.TenantID, input.Identity.UserID, input.DepartmentID, input.DepartmentBudgetID, input.BudgetMode, amount, reason, input.Mode, input.FlowID}
	encoded, err := common.Marshal(intent)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	digest := sha256.Sum256(encoded)
	local := SubmitQuotaRequestInput{TenantId: input.TenantID, DepartmentId: input.DepartmentID, DepartmentBudgetId: input.DepartmentBudgetID, BudgetMode: input.BudgetMode, RequesterUserId: input.Identity.UserID, RequestReason: reason, IdempotencyKey: key, RequestPayloadHash: hex.EncodeToString(digest[:])}
	if result, found, err := s.successfulReplay(local); found || err != nil {
		return result, err
	}
	wallet, err := s.WalletSnapshot(ctx, input.Identity.UserID)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	p, _ := decimal.NewFromString(wallet.QuotaPerUnit)
	usd, _ := decimal.NewFromString(amount)
	quotaDecimal := usd.Mul(p)
	if !quotaDecimal.Equal(quotaDecimal.Truncate(0)) || quotaDecimal.GreaterThan(decimal.NewFromInt(common.MaxWalletQuota)) {
		return HoseQuotaRequestResult{}, QuotaRequestHoseError("QUOTA_REQUEST_AMOUNT_INVALID")
	}
	quota, err := common.WalletQuotaFromDecimalStrict(quotaDecimal)
	if err != nil || quota <= 0 {
		return HoseQuotaRequestResult{}, QuotaRequestHoseError("QUOTA_REQUEST_AMOUNT_INVALID")
	}
	local.RequestedQuota = int64(quota)
	if input.RequestedQuota != nil && *input.RequestedQuota != local.RequestedQuota {
		return HoseQuotaRequestResult{}, QuotaRequestHoseError("QUOTA_REQUEST_AMOUNT_INVALID")
	}
	if err := s.validateLocal(local); err != nil {
		return HoseQuotaRequestResult{}, err
	}
	staff, err := s.resolveStaff(ctx, binding)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	var flow HoseFlow
	if input.Mode == "existing" {
		flow, err = s.ownFlow(ctx, staff, input.FlowID)
	} else {
		if err := s.api.ValidateTemplate(ctx, staff); err != nil {
			return HoseQuotaRequestResult{}, err
		}
		freshBinding, identityErr := s.applicant(ctx, input.Identity, input.TenantID)
		if identityErr != nil {
			return HoseQuotaRequestResult{}, identityErr
		}
		if freshBinding.Id != binding.Id || freshBinding.CorpId != binding.CorpId || freshBinding.ExternalUserId != binding.ExternalUserId || freshBinding.UpdatedAt != binding.UpdatedAt {
			return HoseQuotaRequestResult{}, QuotaRequestHoseError("HOSE_IDENTITY_MISMATCH")
		}
		flow, err = s.api.CreateAndSubmit(ctx, staff, HoseCreateInput{OuterCode: "new-api-" + common.GetUUID(), Title: "HTH额度申请", RequestReason: reason, RequestedAmountUSD: amount, UsedAmountUSD: wallet.UsedAmountUSD, RemainingAmountUSD: wallet.RemainingAmountUSD})
	}
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	if !flow.Ready && input.Mode == "create" {
		for range 3 {
			if ctx.Err() != nil {
				return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_SUBMISSION_UNCONFIRMED", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: true}
			}
			timer := time.NewTimer(300 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_SUBMISSION_UNCONFIRMED", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: true}
			case <-timer.C:
			}
			updatedFlow, readErr := s.api.GetFlow(ctx, staff, flow.ID)
			if readErr != nil {
				return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_SUBMISSION_UNCONFIRMED", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: true}
			}
			flow = updatedFlow
			if flow.Ready {
				break
			}
		}
	}
	if !validHoseQuotaFlow(flow, staff) || !flow.Ready {
		return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_SUBMISSION_UNCONFIRMED", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: input.Mode == "create"}
	}
	if flow.RequestedAmountUSD != amount {
		return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_AMOUNT_MISMATCH", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: input.Mode == "create"}
	}
	remoteReason, err := normalizeQuotaRequestReason(flow.RequestReason)
	if err != nil || remoteReason != reason {
		return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_REASON_MISMATCH", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: input.Mode == "create"}
	}
	if input.Mode == "create" && (flow.UsedAmountUSD != wallet.UsedAmountUSD || flow.RemainingAmountUSD != wallet.RemainingAmountUSD) {
		return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "HOSE_FLOW_CHANGED", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: true}
	}
	walletJSON, err := common.Marshal(wallet)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	remoteJSON, err := common.Marshal(flow)
	if err != nil {
		return HoseQuotaRequestResult{}, err
	}
	var result HoseQuotaRequestResult
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		txService := NewHoseQuotaRequestService(tx, s.api)
		if replay, found, err := txService.successfulReplay(local); found || err != nil {
			result = replay
			return err
		}
		current, err := txService.applicant(ctx, input.Identity, input.TenantID)
		if err != nil {
			return err
		}
		if current.Id != binding.Id || current.ExternalUserId != binding.ExternalUserId || current.CorpId != binding.CorpId || current.UpdatedAt != binding.UpdatedAt {
			return QuotaRequestHoseError("HOSE_IDENTITY_MISMATCH")
		}
		if err := txService.validateLocal(local); err != nil {
			return err
		}
		item, err := NewQuotaRequestService(tx).submit(local, false)
		if err != nil {
			return err
		}
		now := common.GetTimestamp()
		link := entmodel.QuotaRequestHoseLink{QuotaRequestId: item.Id, TenantId: input.TenantID, RequesterUserId: input.Identity.UserID, HoseCorpId: flow.CorporationID, HoseFlowId: flow.ID, HoseFlowKey: hoseQuotaFlowKey(flow.CorporationID, flow.ID), HoseCode: flow.Code, HoseMode: input.Mode, HoseStaffId: staff.ID, SpecificationId: flow.SpecificationID, RequestedQuota: local.RequestedQuota, RequestedUSD: amount, OuterCode: flow.OuterCode, WalletSnapshot: string(walletJSON), RemoteSnapshot: string(remoteJSON), RemoteState: flow.State, VerifiedAt: now, ConfigurationVersion: HoseCorporationID, CreatedAt: now, UpdatedAt: now}
		if err := tx.Create(&link).Error; err != nil {
			return err
		}
		if err := NewAdminActionService(tx).Write(AdminActionInput{TenantId: input.TenantID, ActorId: input.Identity.UserID, ActionType: AdminActionQuotaRequestSubmit, ObjectType: AdminObjectQuotaRequest, ObjectId: strconv.Itoa(item.Id), DiffSummary: "Submitted employee quota request with Hose document", Payload: map[string]any{"department_id": item.DepartmentId, "department_budget_id": item.DepartmentBudgetId, "requested_quota": item.RequestedQuota, "hose_flow_id": flow.ID, "hose_code": flow.Code, "hose_mode": input.Mode}}); err != nil {
			return err
		}
		summary := hoseQuotaSummary(link)
		item.HoseLink = &summary
		result = HoseQuotaRequestResult{Item: item, Link: summary}
		return nil
	})
	if err != nil {
		if replay, found, replayErr := s.successfulReplay(local); found {
			return replay, replayErr
		}
		var linked entmodel.QuotaRequestHoseLink
		if lookupErr := s.db.Where("hose_flow_key = ?", hoseQuotaFlowKey(flow.CorporationID, flow.ID)).First(&linked).Error; lookupErr == nil {
			return HoseQuotaRequestResult{}, QuotaRequestHoseError("HOSE_FLOW_ALREADY_LINKED")
		}
		return HoseQuotaRequestResult{}, &QuotaRequestHoseFailure{Code: "QUOTA_REQUEST_LOCAL_SAVE_FAILED", FlowID: flow.ID, HoseCode: flow.Code, RequireManualCheck: true}
	}
	NewGovernanceNotificationService(s.db).EnqueueQuotaRequestSubmitted(result.Item, input.Identity.UserID)
	return result, nil
}

func validHoseQuotaFlow(flow HoseFlow, staff HoseStaff) bool {
	return flow.ID != "" && flow.Active && flow.CorporationID == HoseCorporationID && flow.OwnerID == staff.ID && flow.SubmitterID == staff.ID && strings.HasPrefix(flow.SpecificationID, HoseSpecificationOriginalID+":") && flow.Currency == "USD" && slices.Contains([]string{"approving", "paid", "archived"}, flow.State)
}

func hoseQuotaFlowKey(corpID, flowID string) string {
	digest := sha256.Sum256([]byte(corpID + "\x00" + flowID))
	return hex.EncodeToString(digest[:])
}

func hoseQuotaSummary(link entmodel.QuotaRequestHoseLink) QuotaRequestHoseSummary {
	return QuotaRequestHoseSummary{FlowID: link.HoseFlowId, Code: link.HoseCode, State: link.RemoteState, Mode: link.HoseMode, RequestedAmountUSD: link.RequestedUSD, VerifiedAt: link.VerifiedAt}
}

func LoadQuotaRequestHoseLinks(db *gorm.DB, items []QuotaRequestItem) error {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		if item.RequestPayloadHash != "" {
			ids = append(ids, item.Id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var links []entmodel.QuotaRequestHoseLink
	if err := db.Where("quota_request_id IN ?", ids).Find(&links).Error; err != nil {
		return err
	}
	byID := make(map[int]QuotaRequestHoseSummary, len(links))
	for _, link := range links {
		byID[link.QuotaRequestId] = hoseQuotaSummary(link)
	}
	for i := range items {
		if summary, ok := byID[items[i].Id]; ok {
			items[i].HoseLink = &summary
		}
	}
	return nil
}

func (s *HoseQuotaRequestService) Context(ctx context.Context, identity model.AuthSessionIdentity, tenantID, departmentID, budgetID int) (HoseQuotaContext, error) {
	result := HoseQuotaContext{Enabled: true, IdentityStatus: "unverified", WalletScope: "user_wallet_total", ReasonMaxLength: QuotaRequestReasonMaxLength}
	binding, err := s.applicant(ctx, identity, tenantID)
	if err != nil {
		return result, err
	}
	staff, err := s.resolveStaff(ctx, binding)
	if err != nil {
		return result, err
	}
	result.IdentityStatus = "verified"
	result.ApplicantDisplayName = staff.Name
	wallet, err := s.WalletSnapshot(ctx, identity.UserID)
	if err != nil {
		return result, err
	}
	result.UsedAmountUSD, result.RemainingAmountUSD, result.QuotaPerUnit, result.SnapshotAt = wallet.UsedAmountUSD, wallet.RemainingAmountUSD, wallet.QuotaPerUnit, wallet.ObservedAt
	if err := s.api.ValidateTemplate(ctx, staff); err != nil {
		return result, err
	}
	if departmentID > 0 && budgetID > 0 {
		capability, err := NewQuotaRequestService(s.db).GetCapability(tenantID, departmentID, identity.UserID)
		if err != nil {
			return result, err
		}
		result.CanSubmit = capability.CanSubmit && slices.ContainsFunc(capability.Budgets, func(b DepartmentBudgetItem) bool { return b.Id == budgetID })
	}
	return result, nil
}

type hoseQuotaCursor struct {
	User, Tenant, Start, Count int
	Staff, State               string
}

func (s *HoseQuotaRequestService) ListFlows(ctx context.Context, identity model.AuthSessionIdentity, tenantID int, cursor string, count int, state string) (HoseQuotaFlowPage, error) {
	binding, err := s.applicant(ctx, identity, tenantID)
	if err != nil {
		return HoseQuotaFlowPage{}, err
	}
	staff, err := s.resolveStaff(ctx, binding)
	if err != nil {
		return HoseQuotaFlowPage{}, err
	}
	if count == 0 {
		count = 20
	}
	if count < 1 || count > 100 || len(state) > 32 || len(cursor) > 1024 {
		return HoseQuotaFlowPage{}, ErrQuotaRequestInvalidInput
	}
	start := 0
	if cursor != "" {
		data, decodeErr := base64.RawURLEncoding.DecodeString(cursor)
		var c hoseQuotaCursor
		if decodeErr != nil || common.Unmarshal(data, &c) != nil || c.User != identity.UserID || c.Tenant != tenantID || c.Staff != staff.ID || c.State != state || c.Count != count || c.Start < 0 || c.Start > math.MaxInt-count {
			return HoseQuotaFlowPage{}, QuotaRequestHoseError("HOSE_CURSOR_INVALID")
		}
		start = c.Start
	}
	page, err := s.api.ListFlows(ctx, staff, HoseListInput{Start: start, Count: count, State: state})
	if err != nil {
		return HoseQuotaFlowPage{}, err
	}
	items, err := s.flowItems(ctx, page.Items, staff, tenantID, identity.UserID)
	if err != nil {
		return HoseQuotaFlowPage{}, err
	}
	result := HoseQuotaFlowPage{Items: items, HasMore: page.HasMore}
	if page.HasMore {
		if len(page.Items) == 0 {
			return HoseQuotaFlowPage{}, ErrHoseInvalidResponse
		}
		if len(page.Items) > math.MaxInt-start {
			return HoseQuotaFlowPage{}, ErrHoseInvalidResponse
		}
		data, err := common.Marshal(hoseQuotaCursor{User: identity.UserID, Tenant: tenantID, Start: start + len(page.Items), Count: count, Staff: staff.ID, State: state})
		if err != nil {
			return HoseQuotaFlowPage{}, err
		}
		value := base64.RawURLEncoding.EncodeToString(data)
		result.NextCursor = &value
	}
	return result, nil
}

func (s *HoseQuotaRequestService) ownFlow(ctx context.Context, staff HoseStaff, flowID string) (HoseFlow, error) {
	// Resolve authorization in the employee-scoped list before reading details.
	for start := 0; ; {
		if ctx.Err() != nil {
			return HoseFlow{}, ErrHoseUnavailable
		}
		page, err := s.api.ListFlows(ctx, staff, HoseListInput{Start: start, Count: 100})
		if err != nil {
			return HoseFlow{}, err
		}
		for _, flow := range page.Items {
			if flow.CorporationID != HoseCorporationID || flow.OwnerID != staff.ID || flow.SubmitterID != staff.ID {
				return HoseFlow{}, ErrHoseScopeMismatch
			}
			if flow.ID == flowID {
				return s.api.GetFlow(ctx, staff, flowID)
			}
		}
		if !page.HasMore {
			return HoseFlow{}, QuotaRequestHoseError("HOSE_FLOW_NOT_ELIGIBLE")
		}
		if len(page.Items) == 0 {
			return HoseFlow{}, ErrHoseInvalidResponse
		}
		if len(page.Items) > math.MaxInt-start {
			return HoseFlow{}, ErrHoseInvalidResponse
		}
		start += len(page.Items)
	}
}

func (s *HoseQuotaRequestService) GetFlow(ctx context.Context, identity model.AuthSessionIdentity, tenantID int, flowID string) (HoseQuotaFlowItem, error) {
	if flowID == "" || len(flowID) > 128 {
		return HoseQuotaFlowItem{}, ErrQuotaRequestInvalidInput
	}
	binding, err := s.applicant(ctx, identity, tenantID)
	if err != nil {
		return HoseQuotaFlowItem{}, err
	}
	staff, err := s.resolveStaff(ctx, binding)
	if err != nil {
		return HoseQuotaFlowItem{}, err
	}
	flow, err := s.ownFlow(ctx, staff, flowID)
	if err != nil {
		return HoseQuotaFlowItem{}, err
	}
	items, err := s.flowItems(ctx, []HoseFlow{flow}, staff, tenantID, identity.UserID)
	if err != nil {
		return HoseQuotaFlowItem{}, err
	}
	return items[0], nil
}

func (s *HoseQuotaRequestService) flowItems(ctx context.Context, flows []HoseFlow, staff HoseStaff, tenantID, userID int) ([]HoseQuotaFlowItem, error) {
	items := make([]HoseQuotaFlowItem, 0, len(flows))
	flowKeys := make([]string, 0, len(flows))
	for _, flow := range flows {
		if flow.CorporationID != HoseCorporationID || flow.OwnerID != staff.ID || flow.SubmitterID != staff.ID || !strings.HasPrefix(flow.SpecificationID, HoseSpecificationOriginalID+":") {
			return nil, ErrHoseScopeMismatch
		}
		createdAt, submittedAt := flow.CreatedAt, flow.SubmittedAt
		if createdAt >= 1_000_000_000_000 {
			createdAt /= 1000
		}
		if submittedAt >= 1_000_000_000_000 {
			submittedAt /= 1000
		}
		item := HoseQuotaFlowItem{FlowID: flow.ID, Code: flow.Code, Title: flow.Title, State: flow.State, RequestedAmountUSD: flow.RequestedAmountUSD, Currency: flow.Currency, RequestReason: flow.RequestReason, CreatedAt: createdAt, SubmittedAt: submittedAt, Selectable: validHoseQuotaFlow(flow, staff) && (flow.Ready || flow.Selectable)}
		if _, err := normalizeHoseUSD(flow.RequestedAmountUSD); err != nil {
			item.Selectable = false
		}
		if _, err := normalizeQuotaRequestReason(flow.RequestReason); err != nil {
			item.Selectable = false
		}
		if !item.Selectable {
			code := "HOSE_FLOW_NOT_ELIGIBLE"
			item.UnavailableCode = &code
		}
		items = append(items, item)
		flowKeys = append(flowKeys, hoseQuotaFlowKey(flow.CorporationID, flow.ID))
	}
	if len(items) == 0 {
		return items, nil
	}
	var links []entmodel.QuotaRequestHoseLink
	if err := s.db.WithContext(ctx).Select("hose_flow_key", "quota_request_id", "tenant_id", "requester_user_id").Where("hose_flow_key IN ?", flowKeys).Find(&links).Error; err != nil {
		return nil, err
	}
	linksByFlow := make(map[string]entmodel.QuotaRequestHoseLink, len(links))
	for _, link := range links {
		linksByFlow[link.HoseFlowKey] = link
	}
	for i, key := range flowKeys {
		if link, ok := linksByFlow[key]; ok {
			items[i].Selectable = false
			code := "HOSE_FLOW_ALREADY_LINKED"
			items[i].UnavailableCode = &code
			if link.TenantId == tenantID && link.RequesterUserId == userID {
				requestID := link.QuotaRequestId
				items[i].LinkedRequestID = &requestID
			}
		}
	}
	return items, nil
}
