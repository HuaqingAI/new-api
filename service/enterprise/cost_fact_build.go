package enterprise

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

type costFactBuild struct {
	facts       []entmodel.CostHourFact
	refs        []entmodel.CostHourTaskRef
	fingerprint string
	signature   string
	digest      string
	requests    big.Int
	quota       big.Int
	prompt      big.Int
	completion  big.Int
}

type costFactMembers struct {
	departments map[int]entmodel.Department
	byUser      map[int][]entmodel.UserDepartment
	fingerprint string
}

func (s *UsageAggregationService) loadCostFactMembers(ctx context.Context, from, to int64) (costFactMembers, error) {
	result := costFactMembers{departments: make(map[int]entmodel.Department), byUser: make(map[int][]entmodel.UserDepartment)}
	var departments []entmodel.Department
	if err := s.db.WithContext(ctx).Select("id", "tenant_id", "name", "parent_id", "status").Order("id").Limit(100_001).Find(&departments).Error; err != nil {
		return result, err
	}
	if len(departments) > 100_000 {
		return result, ErrUsageCostDepartmentLimit
	}
	var members []entmodel.UserDepartment
	if err := s.db.WithContext(ctx).Where("(joined_at = 0 OR joined_at < ?) AND (left_at = 0 OR left_at >= ?)", to, from).Order("id").Limit(100_001).Find(&members).Error; err != nil {
		return result, err
	}
	if len(members) > 100_000 {
		return result, ErrUsageCostMembershipLimit
	}
	for _, department := range departments {
		result.departments[department.Id] = department
	}
	for _, member := range members {
		result.byUser[member.UserId] = append(result.byUser[member.UserId], member)
	}
	data, err := common.Marshal([]any{departments, members})
	if err != nil {
		return result, err
	}
	result.fingerprint = fmt.Sprintf("%x", sha256.Sum256(data))
	return result, nil
}

func (m costFactMembers) scope(userID int, at, from, to int64) (int64, int64, []int) {
	seen := make(map[int]struct{})
	for _, member := range m.byUser[userID] {
		if member.JoinedAt > 0 {
			if member.JoinedAt <= at {
				from = max(from, member.JoinedAt)
			} else {
				to = min(to, member.JoinedAt)
			}
		}
		if member.LeftAt > 0 && member.LeftAt < to-1 {
			boundary := member.LeftAt + 1
			if boundary <= at {
				from = max(from, boundary)
			} else {
				to = min(to, boundary)
			}
		}
		department, exists := m.departments[member.DepartmentId]
		if exists && department.TenantId == member.TenantId && usageMembershipEffectiveAt(member, at) {
			seen[department.Id] = struct{}{}
		}
	}
	ids := make([]int, 0, max(len(seen), 1))
	for id := range seen {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		ids = append(ids, 0)
	}
	slices.Sort(ids)
	return from, to, ids
}

func addCostFactInteger(text string, value int64) (string, error) {
	n, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return "", fmt.Errorf("%w: integer format", ErrCostFactDataInvalid)
	}
	n.Add(n, big.NewInt(value))
	return n.String(), nil
}

// buildCostFactWindow preserves the source multiset; equal physical log rows
// count twice. Only task financial references use the existing tuple rule.
func (s *UsageAggregationService) buildCostFactWindow(ctx context.Context, window entmodel.CostFactWindow) (costFactBuild, error) {
	result := costFactBuild{}
	members, err := s.loadCostFactMembers(ctx, window.HourStart, window.HourEnd)
	if err != nil {
		return result, err
	}
	result.fingerprint = members.fingerprint
	fundingResolver, err := PrepareCostFundingResolver(ctx, s.db, s.logDB, window.HourStart, window.HourEnd)
	if err != nil {
		return result, err
	}
	buckets := make(map[string]*entmodel.CostHourFact)
	refs := make(map[string]*entmodel.CostHourTaskRef)
	const memoryBudget = 128 << 20
	retainedBytes := fundingResolver.retainedBytes
	var multiset big.Int
	modulus := new(big.Int).Lsh(big.NewInt(1), 256)
	rows, err := s.logDB.WithContext(ctx).Model(&model.Log{}).Select("user_id", "channel_id", "created_at", "quota", "prompt_tokens", "completion_tokens", "other", "request_id").Where("type = ? AND created_at >= ? AND created_at < ?", model.LogTypeConsume, window.HourStart, window.HourEnd).Rows()
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		var row model.Log
		if err := s.logDB.ScanRows(rows, &row); err != nil {
			return result, fmt.Errorf("%w: consume row conversion", ErrCostFactDataInvalid)
		}
		// Reject oversized source rows before parsing or copying their JSON.
		if len(row.Other) > memoryBudget-retainedBytes {
			return result, ErrUsageCostQueryLimit
		}
		from, to, ids := members.scope(row.UserId, row.CreatedAt, window.HourStart, window.HourEnd)
		departments, err := common.Marshal(ids)
		if err != nil {
			return result, err
		}
		funding := fundingResolver.Resolve(row)
		fundingIdentity, err := common.Marshal(funding)
		if err != nil {
			return result, err
		}
		identity := fmt.Sprintf("%d/%d/%d/%d/%s/%s", row.UserId, row.ChannelId, from, to, departments, fundingIdentity)
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
		fact := buckets[key]
		if fact == nil {
			// Reserve the actual variable payload plus fixed bucket/map storage.
			// Eight bytes per payload byte conservatively cover the retained
			// string, JSON escaping (up to six bytes), and digest workspace.
			available := memoryBudget - retainedBytes - len(row.Other)
			if available < 1536 || len(departments) > (available-1536)/8 {
				return result, ErrUsageCostQueryLimit
			}
			retainedBytes += 1536 + 8*len(departments)
			fact = &entmodel.CostHourFact{DatasetID: window.DatasetID, HourStart: window.HourStart, Generation: window.BuildingGeneration, BucketKey: key, UserID: row.UserId, ChannelID: row.ChannelId, SegmentFrom: from, SegmentTo: to, DirectDepartmentIDs: string(departments), DirectDepartmentSetHash: fmt.Sprintf("%x", sha256.Sum256(departments)), RawRequestCount: "0", RawQuota: "0", RawPromptTokens: "0", RawCompletionTokens: "0", NormalPositiveQuota: "0"}
			funding.applyFact(fact)
			buckets[key] = fact
		} else if fact.UserID != row.UserId || fact.ChannelID != row.ChannelId || fact.SegmentFrom != from || fact.SegmentTo != to || fact.DirectDepartmentIDs != string(departments) || costFundingFromFact(*fact) != funding {
			return result, fmt.Errorf("%w: bucket identity collision", ErrCostFactDataInvalid)
		}
		fact.RawRequestCount, err = addCostFactInteger(fact.RawRequestCount, 1)
		if err != nil {
			return result, err
		}
		fact.RawQuota, err = addCostFactInteger(fact.RawQuota, int64(row.Quota))
		if err != nil {
			return result, err
		}
		fact.RawPromptTokens, err = addCostFactInteger(fact.RawPromptTokens, int64(row.PromptTokens))
		if err != nil {
			return result, err
		}
		fact.RawCompletionTokens, err = addCostFactInteger(fact.RawCompletionTokens, int64(row.CompletionTokens))
		if err != nil {
			return result, err
		}
		result.requests.Add(&result.requests, big.NewInt(1))
		result.quota.Add(&result.quota, big.NewInt(int64(row.Quota)))
		result.prompt.Add(&result.prompt, big.NewInt(int64(row.PromptTokens)))
		result.completion.Add(&result.completion, big.NewInt(int64(row.CompletionTokens)))
		isTask := gjson.Get(row.Other, "is_task").Bool() || gjson.Get(row.Other, "task_id").Exists() || gjson.Get(row.Other, "task_billing").Exists()
		taskID := gjson.Get(row.Other, "task_id").String()
		actualExists := gjson.Get(row.Other, "actual_quota").Exists()
		fundingSignature, err := costFundingSignature(row, funding)
		if err != nil {
			return result, err
		}
		canonical, err := common.Marshal([]any{row.UserId, row.ChannelId, row.CreatedAt, row.Quota, row.PromptTokens, row.CompletionTokens, isTask, taskID, actualExists, string(fundingSignature)})
		if err != nil {
			return result, err
		}
		digest := sha256.Sum256(canonical)
		multiset.Add(&multiset, new(big.Int).SetBytes(digest[:])).Mod(&multiset, modulus)
		if isTask {
			if fact.TaskClassifiedCount == math.MaxInt64 {
				return result, ErrUsageCostQueryLimit
			}
			fact.TaskClassifiedCount++
			if taskID == "" {
				fact.UnidentifiedTaskCount++
			}
			if taskID != "" && !actualExists {
				tuple, err := common.Marshal([]any{row.UserId, row.ChannelId, taskID})
				if err != nil {
					return result, err
				}
				taskKey := fmt.Sprintf("%x", sha256.Sum256(tuple))
				ref := refs[taskKey]
				if ref == nil {
					available := memoryBudget - retainedBytes - len(row.Other)
					payloadBytes := len(taskID) + len(departments)
					if available < 1024 || payloadBytes > (available-1024)/8 {
						return result, ErrUsageCostQueryLimit
					}
					retainedBytes += 1024 + 8*payloadBytes
					ref = &entmodel.CostHourTaskRef{DatasetID: window.DatasetID, Generation: window.BuildingGeneration, HourStart: window.HourStart, TaskKey: taskKey, TaskID: strings.Clone(taskID), UserID: row.UserId, ChannelID: row.ChannelId, FirstCreatedAt: row.CreatedAt, DirectDepartmentIDs: string(departments)}
					funding.applyRef(ref)
					refs[taskKey] = ref
				} else if ref.TaskID != taskID || ref.UserID != row.UserId || ref.ChannelID != row.ChannelId {
					return result, fmt.Errorf("%w: task identity collision", ErrCostFactDataInvalid)
				}
				if costFundingFromRef(*ref) != funding {
					// Once the tuple disagrees, a later matching row must not make
					// its financial attribution known again.
					(CostFundingAttribution{AttributionStatus: CostFundingConflict}).applyRef(ref)
				}
				if ref.InitialLogCount == math.MaxInt64 {
					return result, ErrUsageCostQueryLimit
				}
				ref.InitialLogCount++
				if row.CreatedAt < ref.FirstCreatedAt {
					if ref.DirectDepartmentIDs != string(departments) {
						available := memoryBudget - retainedBytes - len(row.Other)
						if len(departments) > available/8 {
							return result, ErrUsageCostQueryLimit
						}
						// Overcount the old string until this whole build ends,
						// rather than assuming the allocator has released it.
						retainedBytes += 8 * len(departments)
						ref.DirectDepartmentIDs = string(departments)
					}
					ref.FirstCreatedAt = row.CreatedAt
				}
			}
		} else {
			if fact.NormalCount == math.MaxInt64 {
				return result, ErrUsageCostQueryLimit
			}
			fact.NormalCount++
			if row.Quota > 0 {
				fact.NormalPositiveQuota, err = addCostFactInteger(fact.NormalPositiveQuota, int64(row.Quota))
				if err != nil {
					return result, err
				}
			} else if row.Quota < 0 {
				fact.NormalNegativeCount++
			}
		}
		// A pathological hour cannot consume unbounded memory. It is skipped as
		// a whole; partial financial denominators are never published.
		if len(buckets)+len(refs) > 65_536 {
			return result, ErrUsageCostQueryLimit
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if err := rows.Close(); err != nil {
		return result, err
	}
	for _, fact := range buckets {
		result.facts = append(result.facts, *fact)
	}
	for _, ref := range refs {
		result.refs = append(result.refs, *ref)
	}
	slices.SortFunc(result.facts, func(a, b entmodel.CostHourFact) int { return strings.Compare(a.BucketKey, b.BucketKey) })
	slices.SortFunc(result.refs, func(a, b entmodel.CostHourTaskRef) int { return strings.Compare(a.TaskKey, b.TaskKey) })
	normalizedFacts := slices.Clone(result.facts)
	normalizedRefs := slices.Clone(result.refs)
	for i := range normalizedFacts {
		normalizedFacts[i].Generation = ""
	}
	for i := range normalizedRefs {
		normalizedRefs[i].Generation = ""
	}
	data, err := common.Marshal([]any{normalizedFacts, normalizedRefs})
	if err != nil {
		return result, err
	}
	result.digest = fmt.Sprintf("%x", sha256.Sum256(data))
	result.signature = fmt.Sprintf("%s/%s/%s/%s/%064x", result.requests.String(), result.quota.String(), result.prompt.String(), result.completion.String(), &multiset)
	currentMembers, err := s.loadCostFactMembers(ctx, window.HourStart, window.HourEnd)
	if err != nil {
		return result, err
	}
	if currentMembers.fingerprint != result.fingerprint {
		return result, ErrCostFactMetadataChanged
	}
	var expected []entmodel.UsageScopeSnapshot
	if err := s.db.WithContext(ctx).Select("request_count", "quota", "prompt_tokens", "completion_tokens").Where("tenant_id = ? AND scope_type = ? AND window_start = ? AND window_end = ?", 0, entmodel.UsageScopeTypeTenant, window.HourStart, window.HourEnd).Find(&expected).Error; err != nil {
		return result, err
	}
	var requests, quota, prompt, completion big.Int
	for _, snapshot := range expected {
		requests.Add(&requests, big.NewInt(snapshot.RequestCount))
		quota.Add(&quota, big.NewInt(snapshot.Quota))
		prompt.Add(&prompt, big.NewInt(snapshot.PromptTokens))
		completion.Add(&completion, big.NewInt(snapshot.CompletionTokens))
	}
	if result.requests.Cmp(&requests) != 0 || result.quota.Cmp(&quota) != 0 || result.prompt.Cmp(&prompt) != 0 || result.completion.Cmp(&completion) != 0 {
		return result, ErrCostFactSourceMismatch
	}
	return result, nil
}

func (s *UsageAggregationService) claimCostFactWindow(ctx context.Context, candidate entmodel.CostFactWindow, taskID, owner string) (entmodel.CostFactWindow, bool, error) {
	now := time.Now().Unix()
	var dataset entmodel.CostFactDataset
	if err := s.db.WithContext(ctx).Select("id", "metadata_revision").First(&dataset, candidate.DatasetID).Error; err != nil {
		return candidate, false, err
	}
	candidate.MembershipRevision = dataset.MetadataRevision
	generation := uuid.NewString()
	result := s.db.WithContext(ctx).Model(&entmodel.CostFactWindow{}).Where("id = ? AND claim_epoch = ? AND (state IN ? OR (state = ? AND claim_until < ?))", candidate.ID, candidate.ClaimEpoch, []string{"pending", "dirty"}, "building", now).Updates(map[string]any{"state": "building", "claim_epoch": gorm.Expr("claim_epoch + 1"), "claim_owner": owner, "claim_task_id": taskID, "claim_until": now + 180, "building_generation": generation, "membership_revision": candidate.MembershipRevision, "attempt_count": gorm.Expr("attempt_count + 1"), "updated_at": now})
	if result.Error != nil || result.RowsAffected == 0 {
		return candidate, false, result.Error
	}
	if err := s.db.WithContext(ctx).First(&candidate, candidate.ID).Error; err != nil {
		return candidate, false, err
	}
	return candidate, true, nil
}

func (s *UsageAggregationService) publishCostFactWindow(ctx context.Context, window entmodel.CostFactWindow, build costFactBuild) error {
	// Staging writes are isolated by an unrepeatable generation. A lost worker
	// may finish staging but only the current fenced claimant can publish it.
	if len(build.facts) > 0 {
		if err := s.db.WithContext(ctx).CreateInBatches(build.facts, 30).Error; err != nil {
			return err
		}
	}
	if len(build.refs) > 0 {
		if err := s.db.WithContext(ctx).CreateInBatches(build.refs, 50).Error; err != nil {
			return err
		}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dataset entmodel.CostFactDataset
		if err := model.LockForUpdate(tx).First(&dataset, window.DatasetID).Error; err != nil {
			return err
		}
		locked, err := lockCostFactClaim(tx, window)
		if err != nil {
			return err
		}
		now := time.Now().Unix()
		if dataset.MetadataRevision != window.MembershipRevision {
			return ErrCostFactMetadataChanged
		}
		var events []entmodel.CostFactSourceEvent
		if err := tx.Where("dataset_id = ? AND state IN ? AND effect = ? AND range_from < ? AND range_to > ?", dataset.ID, []string{"intent", "applying"}, "invalidate", window.HourEnd, window.HourStart).Find(&events).Error; err != nil {
			return err
		}
		fenced := false
		for _, event := range events {
			fenced = fenced || max(event.RangeFrom, event.Cursor) < window.HourEnd
		}
		state := "ready"
		if fenced || locked.DirtySeq != window.DirtySeq {
			state = "dirty"
		}
		updated := tx.Model(&entmodel.CostFactWindow{}).Where("id = ? AND claim_epoch = ? AND claim_owner = ? AND state = ?", window.ID, window.ClaimEpoch, window.ClaimOwner, "building").Updates(map[string]any{"state": state, "source_status": "totals_matched", "active_generation": window.BuildingGeneration, "building_generation": "", "processed_seq": window.DirtySeq, "membership_fingerprint": build.fingerprint, "source_signature": build.signature, "fact_digest": build.digest, "raw_request_count": build.requests.String(), "raw_quota": build.quota.String(), "raw_prompt_tokens": build.prompt.String(), "raw_completion_tokens": build.completion.String(), "row_count": build.requests.Int64(), "fact_count": len(build.facts), "task_ref_count": len(build.refs), "skip_reason_code": "", "last_error_summary": "", "published_at": now, "last_audited_at": now, "claim_until": 0, "updated_at": now})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected == 0 {
			return model.ErrSystemTaskLockLost
		}
		return tx.Model(&entmodel.CostFactDataset{}).Where("id = ?", dataset.ID).Update("coverage_revision", gorm.Expr("coverage_revision + 1")).Error
	})
}

// lockCostFactClaim fences every terminal window transition, including skips.
// The caller locks the dataset first and holds this transaction until commit.
func lockCostFactClaim(tx *gorm.DB, window entmodel.CostFactWindow) (entmodel.CostFactWindow, error) {
	var locked entmodel.CostFactWindow
	if err := model.LockForUpdate(tx).First(&locked, window.ID).Error; err != nil {
		return locked, err
	}
	now := time.Now().Unix()
	if locked.ClaimEpoch != window.ClaimEpoch || locked.ClaimOwner != window.ClaimOwner || locked.ClaimTaskID != window.ClaimTaskID || locked.ClaimUntil < now || locked.State != "building" {
		return locked, model.ErrSystemTaskLockLost
	}
	if window.ClaimTaskID == "" {
		return locked, nil
	}
	var lease model.SystemTaskLock
	if err := model.LockForUpdate(tx).Where("task_id = ? AND locked_by = ? AND locked_until >= ?", window.ClaimTaskID, window.ClaimOwner, now).First(&lease).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return locked, model.ErrSystemTaskLockLost
		}
		return locked, err
	}
	var running model.SystemTask
	if err := model.LockForUpdate(tx).Where("task_id = ? AND locked_by = ? AND status = ?", window.ClaimTaskID, window.ClaimOwner, model.SystemTaskStatusRunning).First(&running).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return locked, model.ErrSystemTaskLockLost
		}
		return locked, err
	}
	return locked, nil
}

func costFactSkipCode(err error) string {
	switch {
	case errors.Is(err, ErrCostFactSourceMismatch):
		return "SOURCE_LOGS_INCOMPLETE"
	case errors.Is(err, context.DeadlineExceeded):
		return "WINDOW_TIMEOUT"
	case errors.Is(err, ErrCostFactMetadataChanged):
		return "METADATA_CHANGED"
	case errors.Is(err, ErrCostFactDataInvalid):
		return "INVALID_SOURCE_DATA"
	case errors.Is(err, ErrUsageCostQueryLimit), errors.Is(err, ErrUsageCostDepartmentLimit), errors.Is(err, ErrUsageCostMembershipLimit):
		return "WINDOW_RESOURCE_LIMIT"
	default:
		return "WINDOW_BUILD_FAILED"
	}
}

func (s *UsageAggregationService) skipCostFactWindow(ctx context.Context, window entmodel.CostFactWindow, failure error) error {
	code := costFactSkipCode(failure)
	// The raw driver error can include DSNs or SQL data. Persist a stable code
	// and a bounded domain explanation, never the unfiltered database error.
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dataset entmodel.CostFactDataset
		if err := model.LockForUpdate(tx).First(&dataset, window.DatasetID).Error; err != nil {
			return err
		}
		if _, err := lockCostFactClaim(tx, window); err != nil {
			return err
		}
		result := tx.Model(&entmodel.CostFactWindow{}).Where("id = ? AND claim_epoch = ? AND claim_owner = ? AND state = ?", window.ID, window.ClaimEpoch, window.ClaimOwner, "building").Updates(map[string]any{"state": "skipped", "source_status": "source_mismatch", "skip_reason_code": code, "last_error_summary": code, "building_generation": "", "claim_until": 0, "updated_at": time.Now().Unix()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return model.ErrSystemTaskLockLost
		}
		return tx.Model(&entmodel.CostFactDataset{}).Where("id = ?", window.DatasetID).Update("coverage_revision", gorm.Expr("coverage_revision + 1")).Error
	})
}

func (s *UsageAggregationService) costFactStoresHealthy(ctx context.Context) error {
	for _, db := range []*gorm.DB{s.db, s.logDB} {
		connection, err := db.DB()
		if err != nil {
			return err
		}
		if err := connection.PingContext(ctx); err != nil {
			return err
		}
	}
	return nil
}
