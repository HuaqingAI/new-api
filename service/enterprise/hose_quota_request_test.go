package enterprise_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type quotaHoseFixtureAPI struct {
	staff                                          entservice.HoseStaff
	flow                                           entservice.HoseFlow
	createCalls, resolveCalls, getCalls, listCalls int
	createError                                    error
	getError                                       error
	beforeCreate                                   func(entservice.HoseCreateInput)
	pages                                          []entservice.HoseFlowPage
}

func (f *quotaHoseFixtureAPI) ResolveStaff(_ context.Context, userID, corpID string) (entservice.HoseStaff, error) {
	f.resolveCalls++
	if userID != f.staff.UserID || corpID != f.staff.DingTalkCorpID {
		return entservice.HoseStaff{}, entservice.ErrHoseInvalidIdentity
	}
	return f.staff, nil
}
func (f *quotaHoseFixtureAPI) ValidateTemplate(context.Context, entservice.HoseStaff) error {
	return nil
}
func (f *quotaHoseFixtureAPI) ListFlows(_ context.Context, _ entservice.HoseStaff, input entservice.HoseListInput) (entservice.HoseFlowPage, error) {
	f.listCalls++
	if f.pages != nil {
		if input.Start == 0 {
			return f.pages[0], nil
		}
		return f.pages[len(f.pages)-1], nil
	}
	return entservice.HoseFlowPage{Items: []entservice.HoseFlow{f.flow}}, nil
}
func (f *quotaHoseFixtureAPI) GetFlow(context.Context, entservice.HoseStaff, string) (entservice.HoseFlow, error) {
	f.getCalls++
	if f.getError != nil {
		return entservice.HoseFlow{}, f.getError
	}
	return f.flow, nil
}
func (f *quotaHoseFixtureAPI) CreateAndSubmit(_ context.Context, _ entservice.HoseStaff, input entservice.HoseCreateInput) (entservice.HoseFlow, error) {
	f.createCalls++
	if f.beforeCreate != nil {
		f.beforeCreate(input)
	}
	if f.createError != nil {
		return entservice.HoseFlow{}, f.createError
	}
	f.flow.RequestedAmountUSD = input.RequestedAmountUSD
	f.flow.UsedAmountUSD = input.UsedAmountUSD
	f.flow.RemainingAmountUSD = input.RemainingAmountUSD
	f.flow.RequestReason = input.RequestReason
	f.flow.OuterCode = input.OuterCode
	return f.flow, nil
}

func newHoseQuotaFixture(t *testing.T) (*gorm.DB, *quotaHoseFixtureAPI, entservice.HoseQuotaRequestInput) {
	t.Helper()
	_, db := newQuotaAllocationTestService(t)
	require.NoError(t, db.AutoMigrate(&model.UserSession{}))
	oldP := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldP })
	now := common.GetTimestamp()
	require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Updates(map[string]any{"total_quota": int64(5000000), "remaining": int64(5000000)}).Error)
	require.NoError(t, db.Create(&entmodel.UserDepartment{TenantId: 0, UserId: 2001, DepartmentId: 1, ExternalUserId: "employee-1", ExternalSource: constant.EnterpriseExternalSourceDingTalk, Status: constant.EnterpriseMembershipStatusActive}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkConfig{TenantId: 0, CorpId: "ding-fixture", LoginEnabled: true}).Error)
	require.NoError(t, db.Create(&entmodel.DingTalkIdentity{TenantId: 0, UserId: 2001, CorpId: "ding-fixture", IdentityKey: "employee-1", ExternalUserId: "employee-1", Status: entservice.DingTalkIdentityStatusActive}).Error)
	require.NoError(t, db.Create(&model.UserSession{SID: "hose-fixture-session", UserID: 2001, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, LoginMethod: "dingtalk", ExpiresAt: now + 3600, RefreshHash: "fixture"}).Error)
	staff := entservice.HoseStaff{ID: entservice.HoseCorporationID + ":employee-1", UserID: "employee-1", DingTalkCorpID: "ding-fixture", Name: "Applicant", DefaultDepartment: entservice.HoseCorporationID + ":dept", Departments: []string{entservice.HoseCorporationID + ":dept"}, Active: true}
	api := &quotaHoseFixtureAPI{staff: staff, flow: entservice.HoseFlow{ID: "flow-fixture", Code: "S-fixture", CorporationID: entservice.HoseCorporationID, State: "approving", SpecificationID: entservice.HoseSpecificationOriginalID + ":v1", OwnerID: staff.ID, SubmitterID: staff.ID, RequestReason: "development", RequestedAmountUSD: "1.00", Currency: "USD", Active: true, Ready: true, Selectable: true, VerifiedAt: now}}
	input := entservice.HoseQuotaRequestInput{Identity: model.AuthSessionIdentity{UserID: 2001, SessionID: "hose-fixture-session", UserAuthVersion: 1, SessionVersion: 1}, TenantID: 0, DepartmentID: 1, DepartmentBudgetID: 1, BudgetMode: entservice.QuotaRequestBudgetModeDepartment, RequestedAmountUSD: "1.00", RequestReason: "development", IdempotencyKey: "stable-hose-request", Mode: "create"}
	return db, api, input
}

func TestHoseQuotaRequestSubmitsRemoteBeforeAtomicLocalApplication(t *testing.T) {
	db, api, input := newHoseQuotaFixture(t)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 2001).Updates(map[string]any{"quota": 500000, "used_quota": 250000}).Error)
	require.NoError(t, db.Create(&model.UserSubscription{UserId: 2001, PlanId: 0, AmountTotal: 500000, AmountUsed: 100000, Status: "active", SourceType: model.SubscriptionSourceTypeOrder, EndTime: time.Now().Unix() + 3600}).Error)
	api.beforeCreate = func(req entservice.HoseCreateInput) {
		for _, table := range []any{&entmodel.QuotaRequest{}, &entmodel.QuotaRequestHoseLink{}, &entmodel.GovernanceNotificationDelivery{}} {
			var count int64
			require.NoError(t, db.Model(table).Count(&count).Error)
			assert.Zero(t, count)
		}
		assert.Equal(t, "0.50", req.UsedAmountUSD)
		assert.Equal(t, "1.80", req.RemainingAmountUSD)
		assert.Equal(t, "1.00", req.RequestedAmountUSD)
	}
	svc := entservice.NewHoseQuotaRequestService(db, api)
	result, err := svc.Submit(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, int64(500000), result.Item.RequestedQuota)
	assert.Equal(t, entmodel.QuotaRequestStatusSubmitted, result.Item.Status)
	assert.Equal(t, api.flow.ID, result.Link.FlowID)
	var request entmodel.QuotaRequest
	require.NoError(t, db.First(&request, result.Item.Id).Error)
	assert.NotEmpty(t, request.RequestPayloadHash)
	var link entmodel.QuotaRequestHoseLink
	require.NoError(t, db.Where("quota_request_id = ?", request.Id).First(&link).Error)
	assert.Equal(t, api.flow.ID, link.HoseFlowId)
	var budget entmodel.DepartmentBudget
	require.NoError(t, db.First(&budget, 1).Error)
	assert.Equal(t, int64(5000000), budget.Remaining, "application does not allocate or reserve budget")
	var allocations int64
	require.NoError(t, db.Model(&entmodel.QuotaAllocation{}).Count(&allocations).Error)
	assert.Zero(t, allocations)
	common.QuotaPerUnit = 1000000
	input.RequestedAmountUSD = "1.0"
	input.RequestReason = "  development  "
	replayed, err := svc.Submit(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, result.Item.Id, replayed.Item.Id)
	assert.Equal(t, 1, api.createCalls)
	assert.Equal(t, 1, api.resolveCalls, "successful replay must not call Hose")
	input.RequestedAmountUSD = "2.00"
	_, err = svc.Submit(context.Background(), input)
	var failure *entservice.QuotaRequestHoseFailure
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, "IDEMPOTENCY_CONFLICT", failure.Code)
	assert.Equal(t, 1, api.createCalls)
}

func TestHoseQuotaRequestFailureNeverLeavesLocalApplication(t *testing.T) {
	for _, tc := range []struct {
		name        string
		remoteError error
		afterRemote bool
	}{
		{name: "remote rejected", remoteError: entservice.ErrHoseRejected},
		{name: "remote uncertain", remoteError: entservice.ErrHoseUncertain},
		{name: "budget depleted after remote confirmation", afterRemote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, api, input := newHoseQuotaFixture(t)
			api.createError = tc.remoteError
			if tc.afterRemote {
				api.beforeCreate = func(entservice.HoseCreateInput) {
					require.NoError(t, db.Model(&entmodel.DepartmentBudget{}).Where("id = ?", 1).Update("remaining", 0).Error)
				}
			}
			_, err := entservice.NewHoseQuotaRequestService(db, api).Submit(context.Background(), input)
			require.Error(t, err)
			if tc.afterRemote {
				var failure *entservice.QuotaRequestHoseFailure
				require.ErrorAs(t, err, &failure)
				assert.Equal(t, "QUOTA_REQUEST_LOCAL_SAVE_FAILED", failure.Code)
				assert.True(t, failure.RequireManualCheck)
				assert.Equal(t, api.flow.ID, failure.FlowID)
			} else {
				assert.ErrorIs(t, err, tc.remoteError)
			}
			assert.Equal(t, 1, api.createCalls)
			for _, table := range []any{&entmodel.QuotaRequest{}, &entmodel.QuotaRequestHoseLink{}, &entmodel.QuotaAllocation{}, &entmodel.GovernanceNotificationDelivery{}} {
				var count int64
				require.NoError(t, db.Model(table).Count(&count).Error)
				assert.Zero(t, count)
			}
		})
	}
}

func TestHoseQuotaRequestRejectsInvalidIdentityAndAmountsBeforeRemoteWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*gorm.DB, *entservice.HoseQuotaRequestInput)
	}{
		{name: "PAT has no session", edit: func(_ *gorm.DB, i *entservice.HoseQuotaRequestInput) { i.Identity.SessionID = "" }},
		{name: "cross tenant", edit: func(_ *gorm.DB, i *entservice.HoseQuotaRequestInput) { i.TenantID = 99 }},
		{name: "expired session", edit: func(db *gorm.DB, _ *entservice.HoseQuotaRequestInput) {
			require.NoError(t, db.Model(&model.UserSession{}).Where("sid = ?", "hose-fixture-session").Update("expires_at", 1).Error)
		}},
		{name: "wrong login method", edit: func(db *gorm.DB, _ *entservice.HoseQuotaRequestInput) {
			require.NoError(t, db.Model(&model.UserSession{}).Where("sid = ?", "hose-fixture-session").Update("login_method", "password").Error)
		}},
		{name: "disabled identity", edit: func(db *gorm.DB, _ *entservice.HoseQuotaRequestInput) {
			require.NoError(t, db.Model(&entmodel.DingTalkIdentity{}).Where("user_id = ?", 2001).Update("status", entservice.DingTalkIdentityStatusDisabled).Error)
		}},
		{name: "different DingTalk corporation", edit: func(db *gorm.DB, _ *entservice.HoseQuotaRequestInput) {
			require.NoError(t, db.Model(&entmodel.DingTalkIdentity{}).Where("user_id = ?", 2001).Update("corp_id", "ding-other").Error)
		}},
		{name: "empty reason", edit: func(_ *gorm.DB, i *entservice.HoseQuotaRequestInput) { i.RequestReason = " \n " }},
		{name: "fractional internal unit", edit: func(_ *gorm.DB, i *entservice.HoseQuotaRequestInput) {
			common.QuotaPerUnit = 1.1
			i.RequestedAmountUSD = "0.01"
		}},
		{name: "invalid USD syntax", edit: func(_ *gorm.DB, i *entservice.HoseQuotaRequestInput) { i.RequestedAmountUSD = "1e2" }},
		{name: "missing Hose choice", edit: func(_ *gorm.DB, i *entservice.HoseQuotaRequestInput) { i.Mode = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, api, input := newHoseQuotaFixture(t)
			tc.edit(db, &input)
			_, err := entservice.NewHoseQuotaRequestService(db, api).Submit(context.Background(), input)
			require.Error(t, err)
			assert.Zero(t, api.createCalls)
			var count int64
			require.NoError(t, db.Model(&entmodel.QuotaRequest{}).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestHoseQuotaRequestExistingRequiresOwnListEvidenceAndOneLink(t *testing.T) {
	db, api, input := newHoseQuotaFixture(t)
	input.Mode = "existing"
	input.FlowID = api.flow.ID
	other := api.flow
	other.ID = "earlier-page"
	api.pages = []entservice.HoseFlowPage{{Items: []entservice.HoseFlow{other}, HasMore: true}, {Items: []entservice.HoseFlow{api.flow}}}
	svc := entservice.NewHoseQuotaRequestService(db, api)
	result, err := svc.Submit(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, api.flow.ID, result.Link.FlowID)
	assert.Zero(t, api.createCalls)
	assert.Equal(t, 2, api.listCalls)
	assert.Equal(t, 1, api.getCalls)
	input.IdempotencyKey = "different-intent"
	_, err = svc.Submit(context.Background(), input)
	var failure *entservice.QuotaRequestHoseFailure
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, "HOSE_FLOW_ALREADY_LINKED", failure.Code)
	var count int64
	require.NoError(t, db.Model(&entmodel.QuotaRequest{}).Count(&count).Error)
	assert.Equal(t, int64(1), count, "the unique link conflict rolls back the second request")
	input.FlowID = "not-in-own-list"
	input.IdempotencyKey = "unrelated-target"
	_, err = svc.Submit(context.Background(), input)
	require.Error(t, err)
	assert.Equal(t, 2, api.getCalls, "unproven IDs are not read through the application token")
}

func TestHoseWalletSnapshotIncludesAllWalletsWithoutDoubleCountingUsage(t *testing.T) {
	db, api, _ := newHoseQuotaFixture(t)
	now := common.GetTimestamp()
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 2001).Updates(map[string]any{"quota": 100000, "used_quota": 150000}).Error)
	personal := model.UserSubscription{UserId: 2001, AmountTotal: 500000, AmountUsed: 200000, Status: "active", SourceType: model.SubscriptionSourceTypeOrder, EndTime: now + 3600}
	require.NoError(t, db.Create(&personal).Error)
	for _, tc := range []struct {
		tenant, id                       int
		budgetStatus, sourceType, source string
		remaining                        int64
	}{
		{tenant: 0, id: 20, budgetStatus: entmodel.DepartmentBudgetStatusActive, sourceType: model.SubscriptionSourceTypeEnterprise, remaining: 250000},
		{tenant: 2, id: 21, budgetStatus: entmodel.DepartmentBudgetStatusActive, sourceType: model.SubscriptionSourceTypeEnterprise, remaining: 150000},
		{tenant: 0, id: 22, budgetStatus: entmodel.DepartmentBudgetStatusPaused, sourceType: model.SubscriptionSourceTypeOrder, source: model.SubscriptionSourceTypeEnterpriseV0, remaining: 900000},
	} {
		require.NoError(t, db.Create(&entmodel.DepartmentBudget{Id: tc.id, TenantId: tc.tenant, DepartmentId: 1, Status: tc.budgetStatus, TotalQuota: 1000000}).Error)
		wallet := model.UserSubscription{UserId: 2001, AmountTotal: 1000000, AmountUsed: 1000000 - tc.remaining, Status: "active", SourceType: tc.sourceType, Source: tc.source, EndTime: now + 3600, SourceAllocationId: tc.id}
		require.NoError(t, db.Create(&wallet).Error)
		require.NoError(t, db.Create(&entmodel.QuotaAllocation{Id: tc.id, TenantId: tc.tenant, DepartmentId: 1, DepartmentBudgetId: tc.id, TargetUserId: 2001, WalletId: wallet.Id, Status: entmodel.QuotaAllocationStatusActive}).Error)
	}
	snapshot, err := entservice.NewHoseQuotaRequestService(db, api).WalletSnapshot(context.Background(), 2001)
	require.NoError(t, err)
	assert.Equal(t, int64(150000), snapshot.UsedQuota)
	assert.Equal(t, "0.30", snapshot.UsedAmountUSD)
	assert.Equal(t, int64(800000), snapshot.RemainingQuota)
	assert.Equal(t, "1.60", snapshot.RemainingAmountUSD)
	assert.Len(t, snapshot.WalletIDs, 3)
}

func TestHoseQuotaRequestAtomicLinkRollback(t *testing.T) {
	db, api, input := newHoseQuotaFixture(t)
	// A persistence failure after creating the quota request must roll back
	// that request and its audit, even though the external submission exists.
	api.beforeCreate = func(entservice.HoseCreateInput) {
		require.NoError(t, db.Migrator().DropTable(&entmodel.QuotaRequestHoseLink{}))
	}
	_, err := entservice.NewHoseQuotaRequestService(db, api).Submit(context.Background(), input)
	var failure *entservice.QuotaRequestHoseFailure
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, "QUOTA_REQUEST_LOCAL_SAVE_FAILED", failure.Code)
	assert.True(t, failure.RequireManualCheck)
	var count int64
	require.NoError(t, db.Model(&entmodel.QuotaRequest{}).Count(&count).Error)
	assert.Zero(t, count)
	assert.False(t, errors.Is(err, entservice.ErrHoseRejected))
}

func TestHoseQuotaRequestPendingReadFailurePreservesKnownDocument(t *testing.T) {
	db, api, input := newHoseQuotaFixture(t)
	api.flow.Ready = false
	api.flow.State = "pending"
	api.getError = entservice.ErrHoseUnavailable
	_, err := entservice.NewHoseQuotaRequestService(db, api).Submit(context.Background(), input)
	var failure *entservice.QuotaRequestHoseFailure
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, "HOSE_SUBMISSION_UNCONFIRMED", failure.Code)
	assert.Equal(t, api.flow.ID, failure.FlowID)
	assert.Equal(t, api.flow.Code, failure.HoseCode)
	assert.True(t, failure.RequireManualCheck)
	assert.Equal(t, 1, api.createCalls)
	assert.Equal(t, 1, api.getCalls)
	var count int64
	require.NoError(t, db.Model(&entmodel.QuotaRequest{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestHoseQuotaFlowPageLoadsLinksOnceWithoutExposingOtherRequestIDs(t *testing.T) {
	db, api, input := newHoseQuotaFixture(t)
	flows := make([]entservice.HoseFlow, 0, 5)
	for _, id := range []string{"available", "linked-own", "linked-other-tenant", "linked-other-user", "draft"} {
		flow := api.flow
		flow.ID = id
		if id == "draft" {
			flow.State = "draft"
		}
		flows = append(flows, flow)
	}
	for i, owner := range []struct {
		tenantID, userID int
	}{{0, input.Identity.UserID}, {7, input.Identity.UserID}, {0, 2002}} {
		flow := flows[i+1]
		flowKey := fmt.Sprintf("%x", sha256.Sum256([]byte(flow.CorporationID+"\x00"+flow.ID)))
		require.NoError(t, db.Create(&entmodel.QuotaRequestHoseLink{
			QuotaRequestId: 101 + i, TenantId: owner.tenantID, RequesterUserId: owner.userID,
			HoseCorpId: flow.CorporationID, HoseFlowId: flow.ID, HoseFlowKey: flowKey,
			HoseCode: flow.Code, HoseMode: "existing", HoseStaffId: api.staff.ID,
			SpecificationId: flow.SpecificationID, RequestedUSD: "1.00",
		}).Error)
	}
	api.pages = []entservice.HoseFlowPage{{Items: flows}}
	linkQueries := 0
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:count_hose_link_queries", func(tx *gorm.DB) {
		if tx.Statement.Table == "enterprise_quota_request_hose_links" {
			linkQueries++
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove("test:count_hose_link_queries")) })
	svc := entservice.NewHoseQuotaRequestService(db, api)
	page, err := svc.ListFlows(context.Background(), input.Identity, 0, "", 20, "")
	require.NoError(t, err)
	require.Len(t, page.Items, 5)
	assert.Equal(t, 1, linkQueries, "loading one page must not query associations once per document")
	assert.True(t, page.Items[0].Selectable)
	assert.Nil(t, page.Items[0].LinkedRequestID)
	for _, item := range page.Items[1:4] {
		assert.False(t, item.Selectable)
		require.NotNil(t, item.UnavailableCode)
		assert.Equal(t, "HOSE_FLOW_ALREADY_LINKED", *item.UnavailableCode)
	}
	require.NotNil(t, page.Items[1].LinkedRequestID)
	assert.Equal(t, 101, *page.Items[1].LinkedRequestID)
	assert.Nil(t, page.Items[2].LinkedRequestID)
	assert.Nil(t, page.Items[3].LinkedRequestID)
	assert.False(t, page.Items[4].Selectable)
	require.NotNil(t, page.Items[4].UnavailableCode)
	assert.Equal(t, "HOSE_FLOW_NOT_ELIGIBLE", *page.Items[4].UnavailableCode)

	api.flow = flows[1]
	detail, err := svc.GetFlow(context.Background(), input.Identity, 0, api.flow.ID)
	require.NoError(t, err)
	assert.False(t, detail.Selectable)
	require.NotNil(t, detail.LinkedRequestID)
	assert.Equal(t, 101, *detail.LinkedRequestID)

	api.pages[0].Items = nil
	linkQueries = 0
	page, err = svc.ListFlows(context.Background(), input.Identity, 0, "", 20, "")
	require.NoError(t, err)
	assert.NotNil(t, page.Items)
	assert.Empty(t, page.Items)
	assert.Zero(t, linkQueries)

	invalid := flows[0]
	invalid.OwnerID = "another-employee"
	api.pages[0].Items = []entservice.HoseFlow{invalid}
	_, err = svc.ListFlows(context.Background(), input.Identity, 0, "", 20, "")
	require.ErrorIs(t, err, entservice.ErrHoseScopeMismatch)
	assert.Zero(t, linkQueries)

	api.pages[0].Items = flows
	require.NoError(t, db.Migrator().DropTable(&entmodel.QuotaRequestHoseLink{}))
	page, err = svc.ListFlows(context.Background(), input.Identity, 0, "", 20, "")
	require.Error(t, err)
	assert.Empty(t, page.Items, "a failed association lookup must not expose selectable documents")
}
