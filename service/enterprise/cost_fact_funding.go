package enterprise

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

const (
	CostFundingKnown    = "known"
	CostFundingUnknown  = "unknown"
	CostFundingConflict = "conflict"
	costFundingMemory   = 128 << 20
	costFundingBatch    = 300
)

// CostFundingAttribution describes the grant actually consumed. Membership is
// intentionally absent: it describes usage, not the source of funding.
type CostFundingAttribution struct {
	BillingSource          string
	SubscriptionID         int
	SubscriptionSourceType string
	AllocationID           int
	TenantID               int
	DepartmentBudgetID     int
	BudgetScope            string
	BudgetType             string
	CostOwnerDepartmentID  int
	AttributionStatus      string
}

type costFundingEvidence struct {
	userID          int
	channelID       int
	sourceRaw       string
	subscriptionRaw string
	taskID          string
}

func costLogFundingEvidence(row model.Log) costFundingEvidence {
	source := gjson.Get(row.Other, "billing_source")
	subscription := gjson.Get(row.Other, "subscription_id")
	taskID := gjson.Get(row.Other, "task_id")
	evidence := costFundingEvidence{userID: row.UserId, channelID: row.ChannelId, sourceRaw: source.Raw, subscriptionRaw: subscription.Raw}
	if taskID.Type == gjson.String {
		evidence.taskID = taskID.Str
	}
	// Short-lived preconsume records cannot establish historical provenance:
	// their routine cleanup must not change an already attributed hour.
	return evidence
}

type CostFundingResolver struct {
	byEvidence    map[costFundingEvidence]CostFundingAttribution
	retainedBytes int
}

// Resolve performs no database work and is safe while the source Rows is open.
func (r *CostFundingResolver) Resolve(row model.Log) CostFundingAttribution {
	if attribution, exists := r.byEvidence[costLogFundingEvidence(row)]; exists {
		return attribution
	}
	return CostFundingAttribution{AttributionStatus: CostFundingUnknown}
}

// PrepareCostFundingResolver scans [from,to) before opening the aggregation
// cursor. Closing that cursor before primary-store lookups also supports a
// shared database transaction or a connection pool containing one connection.
func PrepareCostFundingResolver(ctx context.Context, db, logDB *gorm.DB, from, to int64) (*CostFundingResolver, error) {
	resolver := &CostFundingResolver{byEvidence: make(map[costFundingEvidence]CostFundingAttribution)}
	rows, err := logDB.WithContext(ctx).Model(&model.Log{}).Select("user_id", "channel_id", "other").Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, from, to).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	retained := 0
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var row model.Log
		if err := logDB.ScanRows(rows, &row); err != nil {
			return nil, err
		}
		if len(row.Other) > costFundingMemory-retained {
			return nil, ErrUsageCostQueryLimit
		}
		evidence := costLogFundingEvidence(row)
		if _, exists := resolver.byEvidence[evidence]; exists {
			continue
		}
		payload := len(evidence.sourceRaw) + len(evidence.subscriptionRaw) + len(evidence.taskID)
		// Include map/key/value storage and conservative parsing/copy workspace.
		if payload > (costFundingMemory-retained-1024)/8 || retained > costFundingMemory-1024 {
			return nil, ErrUsageCostQueryLimit
		}
		retained += 1024 + 8*payload
		evidence.sourceRaw = strings.Clone(evidence.sourceRaw)
		evidence.subscriptionRaw = strings.Clone(evidence.subscriptionRaw)
		evidence.taskID = strings.Clone(evidence.taskID)
		resolver.byEvidence[evidence] = CostFundingAttribution{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	batch := make([]costFundingEvidence, 0, costFundingBatch)
	for evidence := range resolver.byEvidence {
		batch = append(batch, evidence)
		if len(batch) < costFundingBatch {
			continue
		}
		resolved, err := resolveCostFundingEvidence(ctx, db, batch)
		if err != nil {
			return nil, err
		}
		for i, attribution := range resolved {
			resolver.byEvidence[batch[i]] = attribution
		}
		batch = batch[:0]
	}
	if len(batch) > 0 {
		resolved, err := resolveCostFundingEvidence(ctx, db, batch)
		if err != nil {
			return nil, err
		}
		for i, attribution := range resolved {
			resolver.byEvidence[batch[i]] = attribution
		}
	}
	resolver.retainedBytes = retained
	return resolver, nil
}

// ResolveCostFundingBatch preserves input order. Call it with a closed source
// cursor; all related records are loaded in bounded batches, never per log.
func ResolveCostFundingBatch(ctx context.Context, db *gorm.DB, logs []model.Log) ([]CostFundingAttribution, error) {
	if len(logs) > costFundingMemory/512 {
		return nil, ErrUsageCostQueryLimit
	}
	result := make([]CostFundingAttribution, 0, len(logs))
	for from := 0; from < len(logs); from += costFundingBatch {
		batch := make([]costFundingEvidence, min(costFundingBatch, len(logs)-from))
		for i := range batch {
			if len(logs[from+i].Other)+len(logs[from+i].RequestId) > costFundingMemory {
				return nil, ErrUsageCostQueryLimit
			}
			batch[i] = costLogFundingEvidence(logs[from+i])
		}
		resolved, err := resolveCostFundingEvidence(ctx, db, batch)
		if err != nil {
			return nil, err
		}
		result = append(result, resolved...)
	}
	return result, nil
}

type costFundingOrigin struct {
	source         string
	subscriptionID int
	status         string
}

func parseCostFundingOrigin(sourceRaw, subscriptionRaw string) costFundingOrigin {
	origin := costFundingOrigin{status: CostFundingUnknown}
	if sourceRaw == "" && (subscriptionRaw == "" || subscriptionRaw == "0") {
		return origin
	}
	if sourceRaw != "" {
		value := gjson.Parse(sourceRaw)
		if value.Type != gjson.String || (value.Str != "wallet" && value.Str != "subscription") {
			return costFundingOrigin{status: CostFundingConflict}
		}
		origin.source = "subscription"
		if value.Str == "wallet" {
			origin.source = "wallet"
		}
	}
	if subscriptionRaw != "" {
		id, err := strconv.Atoi(subscriptionRaw)
		if err != nil || id < 0 {
			return costFundingOrigin{status: CostFundingConflict}
		}
		origin.subscriptionID = id
	}
	if origin.source == "wallet" {
		if origin.subscriptionID != 0 {
			return costFundingOrigin{status: CostFundingConflict}
		}
		origin.status = CostFundingKnown
		return origin
	}
	if origin.subscriptionID > 0 {
		origin.source = "subscription"
		origin.status = CostFundingKnown
	}
	return origin
}

func mergeCostFundingOrigin(left, right costFundingOrigin) costFundingOrigin {
	if left.status == CostFundingConflict || right.status == CostFundingConflict {
		return costFundingOrigin{status: CostFundingConflict}
	}
	if left.source != "" && right.source != "" && left.source != right.source {
		return costFundingOrigin{status: CostFundingConflict}
	}
	if left.status != CostFundingKnown {
		return right
	}
	if right.status != CostFundingKnown {
		return left
	}
	if left.source != right.source || left.subscriptionID != right.subscriptionID {
		return costFundingOrigin{status: CostFundingConflict}
	}
	return left
}

type costFundingTaskKey struct {
	userID    int
	channelID int
	taskID    string
}

func resolveCostFundingEvidence(ctx context.Context, db *gorm.DB, evidence []costFundingEvidence) ([]CostFundingAttribution, error) {
	result := make([]CostFundingAttribution, len(evidence))
	taskKeys := make(map[costFundingTaskKey]struct{})
	for _, row := range evidence {
		if row.taskID != "" {
			taskKeys[costFundingTaskKey{row.userID, row.channelID, row.taskID}] = struct{}{}
		}
	}
	taskOrigins := make(map[costFundingTaskKey]costFundingOrigin)
	if len(taskKeys) > 0 {
		query := db.WithContext(ctx).Model(&model.Task{}).Select("user_id", "channel_id", "task_id", "private_data")
		var condition *gorm.DB
		for key := range taskKeys {
			if condition == nil {
				condition = db.Where("user_id = ? AND channel_id = ? AND task_id = ?", key.userID, key.channelID, key.taskID)
			} else {
				condition = condition.Or("user_id = ? AND channel_id = ? AND task_id = ?", key.userID, key.channelID, key.taskID)
			}
		}
		rows, err := query.Where(condition).Rows()
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var key costFundingTaskKey
			var private sql.NullString
			if err := rows.Scan(&key.userID, &key.channelID, &key.taskID, &private); err != nil {
				rows.Close()
				return nil, err
			}
			// SQL collations can compare task IDs less strictly than the
			// protocol. Only the exact requested tuple may supply provenance.
			if _, wanted := taskKeys[key]; !wanted {
				continue
			}
			if _, duplicate := taskOrigins[key]; duplicate {
				taskOrigins[key] = costFundingOrigin{status: CostFundingConflict}
				continue
			}
			if len(private.String) > costFundingMemory {
				taskOrigins[key] = costFundingOrigin{status: CostFundingUnknown}
				continue
			}
			taskOrigins[key] = parseCostFundingOrigin(gjson.Get(private.String, "billing_source").Raw, gjson.Get(private.String, "subscription_id").Raw)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	origins := make([]costFundingOrigin, len(evidence))
	subscriptionIDs := make(map[int]struct{})
	for i, row := range evidence {
		origin := parseCostFundingOrigin(row.sourceRaw, row.subscriptionRaw)
		if row.taskID != "" {
			origin = mergeCostFundingOrigin(origin, taskOrigins[costFundingTaskKey{row.userID, row.channelID, row.taskID}])
		}
		origins[i] = origin
		if origin.status == CostFundingKnown && origin.source == "subscription" {
			subscriptionIDs[origin.subscriptionID] = struct{}{}
		}
	}
	subscriptions := make(map[int]model.UserSubscription)
	allocations := make(map[int]entmodel.QuotaAllocation)
	departments := make(map[int]entmodel.Department)
	if len(subscriptionIDs) > 0 {
		ids := make([]int, 0, len(subscriptionIDs))
		for id := range subscriptionIDs {
			ids = append(ids, id)
		}
		var rows []model.UserSubscription
		if err := db.WithContext(ctx).Select("id", "user_id", "source", "source_type", "source_allocation_id").Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		allocationIDs := make(map[int]struct{})
		for _, row := range rows {
			subscriptions[row.Id] = row
			if row.SourceAllocationId > 0 {
				allocationIDs[row.SourceAllocationId] = struct{}{}
			}
		}
		if len(allocationIDs) > 0 {
			ids = ids[:0]
			for id := range allocationIDs {
				ids = append(ids, id)
			}
			var rows []entmodel.QuotaAllocation
			if err := db.WithContext(ctx).Select("id", "tenant_id", "department_budget_id", "department_id", "target_user_id", "wallet_id", "budget_type_snapshot", "budget_scope_snapshot").Where("id IN ?", ids).Find(&rows).Error; err != nil {
				return nil, err
			}
			departmentIDs := make(map[int]struct{})
			for _, row := range rows {
				allocations[row.Id] = row
				if row.DepartmentId > 0 {
					departmentIDs[row.DepartmentId] = struct{}{}
				}
			}
			if len(departmentIDs) > 0 {
				ids = ids[:0]
				for id := range departmentIDs {
					ids = append(ids, id)
				}
				var rows []entmodel.Department
				// Inactive historical departments still own their grants. Only
				// identity and tenant integrity are relevant to attribution.
				if err := db.WithContext(ctx).Select("id", "tenant_id").Where("id IN ?", ids).Find(&rows).Error; err != nil {
					return nil, err
				}
				for _, row := range rows {
					departments[row.Id] = row
				}
			}
		}
	}
	for i, origin := range origins {
		attribution := CostFundingAttribution{BillingSource: origin.source, SubscriptionID: origin.subscriptionID, AttributionStatus: origin.status}
		if origin.status != CostFundingKnown || origin.source == "wallet" {
			if attribution.AttributionStatus == "" {
				attribution.AttributionStatus = CostFundingUnknown
			}
			result[i] = attribution
			continue
		}
		subscription, exists := subscriptions[origin.subscriptionID]
		if !exists || subscription.UserId != evidence[i].userID {
			attribution.AttributionStatus = CostFundingUnknown
			result[i] = attribution
			continue
		}
		sourceType := strings.TrimSpace(subscription.SourceType)
		if sourceType == "" {
			sourceType = strings.TrimSpace(subscription.Source)
		}
		if sourceType == model.SubscriptionSourceTypeEnterpriseV0 {
			sourceType = model.SubscriptionSourceTypeEnterprise
		}
		attribution.SubscriptionSourceType = sourceType
		switch sourceType {
		case model.SubscriptionSourceTypeOrder, model.SubscriptionSourceTypeAdmin, model.SubscriptionSourceTypeBalance:
			if subscription.SourceAllocationId != 0 {
				attribution.AttributionStatus = CostFundingConflict
			}
		case model.SubscriptionSourceTypeEnterprise:
			allocation, exists := allocations[subscription.SourceAllocationId]
			if !exists || allocation.TargetUserId != evidence[i].userID || allocation.WalletId != subscription.Id || allocation.DepartmentId <= 0 || allocation.DepartmentBudgetId <= 0 ||
				(allocation.BudgetScopeSnapshot != entmodel.DepartmentBudgetScopeDepartment && allocation.BudgetScopeSnapshot != entmodel.DepartmentBudgetScopePublic) ||
				(allocation.BudgetTypeSnapshot != entmodel.DepartmentBudgetTypeBalance && allocation.BudgetTypeSnapshot != entmodel.DepartmentBudgetTypeSubscription) {
				attribution.AttributionStatus = CostFundingUnknown
				break
			}
			department, exists := departments[allocation.DepartmentId]
			if !exists {
				attribution.AttributionStatus = CostFundingUnknown
				break
			}
			if department.TenantId != allocation.TenantId {
				attribution.AttributionStatus = CostFundingConflict
				break
			}
			attribution.AllocationID = allocation.Id
			attribution.TenantID = allocation.TenantId
			attribution.DepartmentBudgetID = allocation.DepartmentBudgetId
			attribution.BudgetScope = allocation.BudgetScopeSnapshot
			attribution.BudgetType = allocation.BudgetTypeSnapshot
			// Public grants belong to their allocation's receiving department too.
			attribution.CostOwnerDepartmentID = allocation.DepartmentId
		default:
			attribution.AttributionStatus = CostFundingUnknown
		}
		result[i] = attribution
	}
	return result, nil
}

func (a CostFundingAttribution) applyFact(fact *entmodel.CostHourFact) {
	fact.BillingSource, fact.SubscriptionID, fact.SubscriptionSourceType = a.BillingSource, a.SubscriptionID, a.SubscriptionSourceType
	fact.AllocationID, fact.TenantID, fact.DepartmentBudgetID = a.AllocationID, a.TenantID, a.DepartmentBudgetID
	fact.BudgetScope, fact.BudgetType = a.BudgetScope, a.BudgetType
	fact.CostOwnerDepartmentID, fact.AttributionStatus = a.CostOwnerDepartmentID, a.AttributionStatus
}

func (a CostFundingAttribution) applyRef(ref *entmodel.CostHourTaskRef) {
	ref.BillingSource, ref.SubscriptionID, ref.SubscriptionSourceType = a.BillingSource, a.SubscriptionID, a.SubscriptionSourceType
	ref.AllocationID, ref.TenantID, ref.DepartmentBudgetID = a.AllocationID, a.TenantID, a.DepartmentBudgetID
	ref.BudgetScope, ref.BudgetType = a.BudgetScope, a.BudgetType
	ref.CostOwnerDepartmentID, ref.AttributionStatus = a.CostOwnerDepartmentID, a.AttributionStatus
}

func costFundingFromRef(ref entmodel.CostHourTaskRef) CostFundingAttribution {
	return CostFundingAttribution{BillingSource: ref.BillingSource, SubscriptionID: ref.SubscriptionID, SubscriptionSourceType: ref.SubscriptionSourceType, AllocationID: ref.AllocationID, TenantID: ref.TenantID, DepartmentBudgetID: ref.DepartmentBudgetID, BudgetScope: ref.BudgetScope, BudgetType: ref.BudgetType, CostOwnerDepartmentID: ref.CostOwnerDepartmentID, AttributionStatus: ref.AttributionStatus}
}

func costFundingFromFact(fact entmodel.CostHourFact) CostFundingAttribution {
	return CostFundingAttribution{BillingSource: fact.BillingSource, SubscriptionID: fact.SubscriptionID, SubscriptionSourceType: fact.SubscriptionSourceType, AllocationID: fact.AllocationID, TenantID: fact.TenantID, DepartmentBudgetID: fact.DepartmentBudgetID, BudgetScope: fact.BudgetScope, BudgetType: fact.BudgetType, CostOwnerDepartmentID: fact.CostOwnerDepartmentID, AttributionStatus: fact.AttributionStatus}
}

// departmentOwner validates published attribution independently of mutable
// source records. Missing or inconsistent provenance never charges a department.
func (a CostFundingAttribution) departmentOwner(departments map[int]entmodel.Department) int {
	if a.AttributionStatus != CostFundingKnown || a.BillingSource != "subscription" || a.SubscriptionSourceType != model.SubscriptionSourceTypeEnterprise ||
		a.SubscriptionID <= 0 || a.AllocationID <= 0 || a.DepartmentBudgetID <= 0 || a.CostOwnerDepartmentID <= 0 ||
		(a.BudgetScope != entmodel.DepartmentBudgetScopeDepartment && a.BudgetScope != entmodel.DepartmentBudgetScopePublic) ||
		(a.BudgetType != entmodel.DepartmentBudgetTypeBalance && a.BudgetType != entmodel.DepartmentBudgetTypeSubscription) {
		return 0
	}
	department, exists := departments[a.CostOwnerDepartmentID]
	if !exists || department.TenantId != a.TenantID {
		return 0
	}
	return a.CostOwnerDepartmentID
}

// Raw JSON is included separately so malformed, absent, and explicit zero
// funding fields remain distinct in source audit signatures.
func costFundingSignature(row model.Log, attribution CostFundingAttribution) ([]byte, error) {
	evidence := costLogFundingEvidence(row)
	return common.Marshal([]any{evidence.sourceRaw, evidence.subscriptionRaw, row.RequestId, attribution})
}
