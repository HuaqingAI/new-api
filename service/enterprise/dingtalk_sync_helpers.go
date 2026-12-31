package enterprise

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"gorm.io/gorm"
)

// A missing department membership can also mean a transfer or a narrower sync
// scope. Disable accounts only when DingTalk confirms the previously bound
// employee no longer exists in this enterprise's address book.
func (s *DingTalkSyncService) disableDepartedUsers(ctx context.Context, taskId int, config entmodel.DingTalkConfig, accessToken string, snapshot *dingTalkSyncSnapshot) {
	if strings.TrimSpace(config.CorpId) == "" {
		return
	}
	var bindings []entmodel.DingTalkIdentity
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND corp_id = ? AND external_user_id <> ?", config.TenantId, strings.TrimSpace(config.CorpId), "").Find(&bindings).Error; err != nil {
		s.logSyncFailure(ctx, taskId, config.TenantId, constant.DingTalkSyncObjectUser, "", "departed_user_query_failed")
		return
	}
	for _, binding := range bindings {
		if ctx.Err() != nil {
			return
		}
		if _, seen := snapshot.seenUserIds[binding.UserId]; seen {
			continue
		}
		var user model.User
		if err := s.db.WithContext(ctx).Where("id = ?", binding.UserId).First(&user).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				s.logSyncFailure(ctx, taskId, config.TenantId, constant.DingTalkSyncObjectUser, binding.ExternalUserId, "departed_user_lookup_failed")
			}
			continue
		}
		if user.Role != common.RoleCommonUser {
			continue
		}
		_, err := s.client.GetUserById(ctx, accessToken, binding.ExternalUserId)
		if err == nil {
			continue
		}
		var apiErr *DingTalkAPIError
		if !errors.As(err, &apiErr) || apiErr.Network || apiErr.Stage != "user_get" || apiErr.HTTPStatus != http.StatusOK || apiErr.ErrCode != 60121 {
			s.logSyncFailure(ctx, taskId, config.TenantId, constant.DingTalkSyncObjectUser, binding.ExternalUserId, "departed_user_verification_failed")
			continue
		}
		disabled, err := model.DisableDepartedDingTalkUserWithDB(s.db.WithContext(ctx), binding)
		if err != nil {
			s.logSyncFailure(ctx, taskId, config.TenantId, constant.DingTalkSyncObjectUser, binding.ExternalUserId, "departed_user_disable_failed")
			continue
		}
		if !disabled {
			continue
		}
		s.incrementTaskCounter(ctx, taskId, "users_updated", 1)
		s.writeLog(ctx, entmodel.DingTalkSyncLog{TaskId: taskId, TenantId: config.TenantId, ObjectType: constant.DingTalkSyncObjectUser, ObjectExternalId: binding.ExternalUserId, Action: constant.DingTalkSyncLogActionDisabled, Status: constant.DingTalkSyncLogStatusSuccess, Message: "departed_user_disabled"})
	}
}

func (s *DingTalkSyncService) disableStaleRecords(ctx context.Context, taskId int, tenantId int, snapshot *dingTalkSyncSnapshot) {
	var departments []entmodel.Department
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND source_type = ?", tenantId, constant.DepartmentSourceTypeDingTalk).Find(&departments).Error; err != nil {
		s.logSyncFailure(ctx, taskId, tenantId, constant.DingTalkSyncObjectDepartment, "", "stale_department_query_failed")
		return
	}
	for _, department := range departments {
		if _, ok := snapshot.seenDepartmentExternalIds[department.ExternalId]; ok {
			continue
		}
		if department.Status == constant.DepartmentStatusDisabled {
			continue
		}
		if err := s.db.WithContext(ctx).Model(&department).Updates(map[string]any{"status": constant.DepartmentStatusDisabled, "sync_status": constant.DepartmentSyncStatusWarning, "sync_error": "not_seen_in_latest_sync"}).Error; err != nil {
			s.logSyncFailure(ctx, taskId, tenantId, constant.DingTalkSyncObjectDepartment, department.ExternalId, "department_disable_failed")
			continue
		}
		s.incrementTaskCounter(ctx, taskId, "departments_disabled", 1)
		s.writeLog(ctx, entmodel.DingTalkSyncLog{TaskId: taskId, TenantId: tenantId, ObjectType: constant.DingTalkSyncObjectDepartment, ObjectExternalId: department.ExternalId, Action: constant.DingTalkSyncLogActionDisabled, Status: constant.DingTalkSyncLogStatusSuccess, Message: "department_disabled"})
	}

	var memberships []entmodel.UserDepartment
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND external_source = ? AND status = ?", tenantId, constant.EnterpriseExternalSourceDingTalk, constant.EnterpriseMembershipStatusActive).Find(&memberships).Error; err != nil {
		s.logSyncFailure(ctx, taskId, tenantId, constant.DingTalkSyncObjectMembership, "", "stale_membership_query_failed")
		return
	}
	for _, membership := range memberships {
		key := fmt.Sprintf("%d:%d:%s", membership.UserId, membership.DepartmentId, membership.ExternalSource)
		if _, ok := snapshot.seenMembershipKeys[key]; ok {
			continue
		}
		now := time.Now().Unix()
		if err := s.db.WithContext(ctx).Model(&membership).Updates(map[string]any{"status": constant.EnterpriseMembershipStatusLeft, "left_at": now}).Error; err != nil {
			s.logSyncFailure(ctx, taskId, tenantId, constant.DingTalkSyncObjectMembership, membership.ExternalUserId, "membership_disable_failed")
			continue
		}
		s.incrementTaskCounter(ctx, taskId, "memberships_disabled", 1)
		s.writeLog(ctx, entmodel.DingTalkSyncLog{TaskId: taskId, TenantId: tenantId, ObjectType: constant.DingTalkSyncObjectMembership, ObjectExternalId: membership.ExternalUserId, Action: constant.DingTalkSyncLogActionDisabled, Status: constant.DingTalkSyncLogStatusSuccess, Message: "membership_left_or_transferred"})
	}

	var ownerRoles []entmodel.DepartmentRole
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND source = ? AND status = ?", tenantId, constant.EnterpriseDepartmentRoleSourceDingTalkOwner, constant.EnterpriseDepartmentRoleStatusActive).Find(&ownerRoles).Error; err != nil {
		s.logSyncFailure(ctx, taskId, tenantId, constant.DingTalkSyncObjectOwner, "", "stale_owner_query_failed")
		return
	}
	for _, role := range ownerRoles {
		key := fmt.Sprintf("%d:%d:%s", role.UserId, role.DepartmentId, role.Source)
		if _, ok := snapshot.seenOwnerKeys[key]; ok {
			continue
		}
		if err := s.db.WithContext(ctx).Model(&role).Updates(map[string]any{"status": constant.EnterpriseDepartmentRoleStatusInactive}).Error; err != nil {
			s.logSyncFailure(ctx, taskId, tenantId, constant.DingTalkSyncObjectOwner, strconv.Itoa(role.UserId), "owner_fact_disable_failed")
			continue
		}
		s.writeLog(ctx, entmodel.DingTalkSyncLog{TaskId: taskId, TenantId: tenantId, ObjectType: constant.DingTalkSyncObjectOwner, ObjectExternalId: strconv.Itoa(role.UserId), Action: constant.DingTalkSyncLogActionDisabled, Status: constant.DingTalkSyncLogStatusSuccess, Message: "owner_fact_inactivated"})
	}
}

func (s *DingTalkSyncService) updateDingTalkIdentity(ctx context.Context, tenantId int, corpId string, dingTalkUser DingTalkDepartmentUserInfo, userId int) (bool, error) {
	identityKey := dingtalkSyncIdentityKey(dingTalkUser)
	if identityKey == "" {
		return false, ErrDingTalkOAuthIdentityMissing
	}
	var existing entmodel.DingTalkIdentity
	err := s.db.WithContext(ctx).Where("tenant_id = ? AND identity_key = ?", tenantId, identityKey).First(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	desired := entmodel.DingTalkIdentity{
		TenantId:       tenantId,
		CorpId:         strings.TrimSpace(corpId),
		IdentityKey:    identityKey,
		UnionId:        strings.TrimSpace(dingTalkUser.UnionId),
		ExternalUserId: strings.TrimSpace(dingTalkUser.UserId),
		Mobile:         strings.TrimSpace(dingTalkUser.Mobile),
		UserId:         userId,
		Status:         DingTalkIdentityStatusActive,
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err := s.db.WithContext(ctx).Create(&desired).Error
		return err == nil, err
	}
	if existing.UserId != userId {
		return false, ErrDingTalkOAuthBindingConflict
	}
	if sameDingTalkSyncIdentity(existing, desired) {
		return false, nil
	}
	result := s.db.WithContext(ctx).Model(&existing).Where("tenant_id = ? AND identity_key = ? AND user_id = ?", tenantId, identityKey, userId).Updates(map[string]any{
		"corp_id":          desired.CorpId,
		"union_id":         desired.UnionId,
		"external_user_id": desired.ExternalUserId,
		"mobile":           desired.Mobile,
		"status":           DingTalkIdentityStatusActive,
	})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		var current entmodel.DingTalkIdentity
		err := s.db.WithContext(ctx).Where("tenant_id = ? AND identity_key = ? AND user_id = ?", tenantId, identityKey, userId).First(&current).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
		if err != nil || !sameDingTalkSyncIdentity(current, desired) {
			return false, ErrDingTalkOAuthBindingConflict
		}
		return false, nil
	}
	return true, nil
}

func sameDingTalkSyncIdentity(current entmodel.DingTalkIdentity, desired entmodel.DingTalkIdentity) bool {
	return current.TenantId == desired.TenantId && current.IdentityKey == desired.IdentityKey && current.UserId == desired.UserId &&
		current.CorpId == desired.CorpId && current.UnionId == desired.UnionId && current.ExternalUserId == desired.ExternalUserId &&
		current.Mobile == desired.Mobile && current.Status == desired.Status
}

func (s *DingTalkSyncService) availableSyncUsername(dingTalkUser DingTalkDepartmentUserInfo) string {
	base := firstReadableEnterpriseUsername(
		dingTalkUser.Name,
		dingTalkUser.Email,
		dingTalkUser.Mobile,
		dingTalkUser.UserId,
		dingTalkUser.UnionId,
	)
	return resolveAvailableEnterpriseUsername(
		s.db.WithContext(context.Background()),
		base,
		dingTalkUser.UserId,
		dingTalkUser.UnionId,
		dingTalkUser.Mobile,
	)
}

func (s *DingTalkSyncService) finishTask(ctx context.Context, taskId int) error {
	var task entmodel.DingTalkSyncTask
	if err := s.db.WithContext(ctx).Where("id = ?", taskId).First(&task).Error; err != nil {
		return err
	}
	status := constant.DingTalkSyncTaskStatusSucceeded
	if task.FailedCount > 0 {
		status = constant.DingTalkSyncTaskStatusFailed
	}
	if err := s.db.WithContext(ctx).Model(&task).Updates(map[string]any{"status": status, "progress": 100, "finished_at": time.Now().Unix(), "active_key": nil}).Error; err != nil {
		return err
	}
	if task.TriggerSource == DingTalkScheduledTrigger {
		updates := map[string]any{"scheduled_full_sync_last_status": status, "scheduled_full_sync_last_error": task.ErrorSummary}
		_ = s.db.WithContext(ctx).Model(&entmodel.DingTalkConfig{}).Where("tenant_id = ?", task.TenantId).Updates(updates).Error
	}
	return nil
}

func (s *DingTalkSyncService) finishTaskFailed(ctx context.Context, taskId int, summary string) {
	var task entmodel.DingTalkSyncTask
	_ = s.db.WithContext(ctx).Where("id = ?", taskId).First(&task).Error
	_ = s.db.WithContext(ctx).Model(&entmodel.DingTalkSyncTask{}).Where("id = ?", taskId).Updates(map[string]any{"status": constant.DingTalkSyncTaskStatusFailed, "progress": 100, "failed_count": gorm.Expr("failed_count + ?", 1), "error_summary": summary, "finished_at": time.Now().Unix(), "active_key": nil}).Error
	if task.TriggerSource == DingTalkScheduledTrigger {
		_ = s.db.WithContext(ctx).Model(&entmodel.DingTalkConfig{}).Where("tenant_id = ?", task.TenantId).Updates(map[string]any{"scheduled_full_sync_last_status": constant.DingTalkSyncTaskStatusFailed, "scheduled_full_sync_last_error": summary}).Error
	}
}

func (s *DingTalkSyncService) logSyncFailure(ctx context.Context, taskId int, tenantId int, objectType string, externalId string, message string) {
	s.incrementTaskCounter(ctx, taskId, "failed_count", 1)
	_ = s.db.WithContext(ctx).Model(&entmodel.DingTalkSyncTask{}).Where("id = ? AND error_summary = ?", taskId, "").Update("error_summary", message).Error
	s.writeLog(ctx, entmodel.DingTalkSyncLog{TaskId: taskId, TenantId: tenantId, ObjectType: objectType, ObjectExternalId: externalId, Action: constant.DingTalkSyncLogActionFailed, Status: constant.DingTalkSyncLogStatusFailed, Message: message})
}

func logDingTalkSyncAPIError(taskId int, tenantId int, departmentId int64, stage string, err error) {
	reason := "unknown"
	httpStatus, errCode := 0, 0
	network, timeout := false, false
	attempts := 0
	var apiErr *DingTalkAPIError
	if errors.As(err, &apiErr) && apiErr != nil {
		httpStatus, errCode, network = apiErr.HTTPStatus, apiErr.ErrCode, apiErr.Network
		timeout, attempts = apiErr.Timeout, apiErr.Attempts
		switch {
		case timeout:
			reason = "timeout"
		case network:
			reason = "network"
		case httpStatus >= http.StatusBadRequest:
			reason = "http"
		case errCode != 0:
			reason = "provider"
		default:
			reason = "invalid_response"
		}
	}
	if errors.Is(err, context.Canceled) {
		reason = "canceled"
	} else if errors.Is(err, context.DeadlineExceeded) {
		reason = "deadline_exceeded"
	}
	// The stage is a fixed call-site label. Do not log the raw error, provider
	// message or request URL: they can contain application secrets or tokens.
	common.SysError(common.LogText("[DingTalk Sync] request failed: task_id=%d tenant_id=%d department_id=%d stage=%s reason=%s http_status=%d err_code=%d network=%t timeout=%t attempts=%d", taskId, tenantId, departmentId, stage, reason, httpStatus, errCode, network, timeout, attempts))
}

func (s *DingTalkSyncService) incrementTaskCounter(ctx context.Context, taskId int, column string, delta int) {
	_ = s.db.WithContext(ctx).Model(&entmodel.DingTalkSyncTask{}).Where("id = ?", taskId).Updates(map[string]any{column: gorm.Expr(column+" + ?", delta), "progress": 80}).Error
}

func (s *DingTalkSyncService) writeLog(ctx context.Context, log entmodel.DingTalkSyncLog) {
	log.Message = truncateSyncText(log.Message, 1024)
	log.ObjectExternalId = truncateSyncText(log.ObjectExternalId, 128)
	_ = s.db.WithContext(ctx).Create(&log).Error
}

func parseDingTalkSyncScope(scope string) []int64 {
	parts := strings.FieldsFunc(scope, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';' || r == ' '
	})
	ids := make([]int64, 0, len(parts))
	seen := map[int64]struct{}{}
	for _, part := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func dingtalkSyncIdentityKey(user DingTalkDepartmentUserInfo) string {
	if strings.TrimSpace(user.UnionId) != "" {
		return "union:" + strings.TrimSpace(user.UnionId)
	}
	if strings.TrimSpace(user.UserId) != "" {
		return "user:" + strings.TrimSpace(user.UserId)
	}
	return ""
}

func dingtalkSyncConflictIdentityKey(conflict entmodel.DingTalkSyncConflict) string {
	if strings.TrimSpace(conflict.UnionId) != "" {
		return "union:" + strings.TrimSpace(conflict.UnionId)
	}
	if strings.TrimSpace(conflict.ExternalUserId) != "" {
		return "user:" + strings.TrimSpace(conflict.ExternalUserId)
	}
	return ""
}

func sameOptionalInt(a *int, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func normalizeDingTalkSyncLogPage(page int, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}

func truncateSyncText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func mapDingTalkSyncTask(task entmodel.DingTalkSyncTask) DingTalkSyncTaskItem {
	return DingTalkSyncTaskItem{
		Id:                  task.Id,
		TenantId:            task.TenantId,
		Mode:                task.Mode,
		Status:              task.Status,
		Progress:            task.Progress,
		DepartmentsCreated:  task.DepartmentsCreated,
		DepartmentsUpdated:  task.DepartmentsUpdated,
		DepartmentsDisabled: task.DepartmentsDisabled,
		UsersCreated:        task.UsersCreated,
		UsersUpdated:        task.UsersUpdated,
		MembershipsCreated:  task.MembershipsCreated,
		MembershipsUpdated:  task.MembershipsUpdated,
		MembershipsDisabled: task.MembershipsDisabled,
		SkippedCount:        task.SkippedCount,
		FailedCount:         task.FailedCount,
		ErrorSummary:        task.ErrorSummary,
		CreatedBy:           task.CreatedBy,
		StartedAt:           task.StartedAt,
		FinishedAt:          task.FinishedAt,
		CreatedAt:           task.CreatedAt,
		UpdatedAt:           task.UpdatedAt,
		TriggerSource:       task.TriggerSource,
		ScheduledFor:        task.ScheduledFor,
		ScheduleRevision:    task.ScheduleRevision,
		ActiveKey:           task.ActiveKey,
		RunnerId:            task.RunnerId,
		ObjectSummary:       []DingTalkSyncObjectSummary{},
	}
}

func mapDingTalkSyncLog(log entmodel.DingTalkSyncLog) DingTalkSyncLogItem {
	return DingTalkSyncLogItem{
		Id:               log.Id,
		TaskId:           log.TaskId,
		TenantId:         log.TenantId,
		ObjectType:       log.ObjectType,
		ObjectExternalId: log.ObjectExternalId,
		Action:           log.Action,
		Status:           log.Status,
		Message:          log.Message,
		CreatedAt:        log.CreatedAt,
	}
}

func (s *DingTalkSyncService) taskObjectSummary(ctx context.Context, taskId int) ([]DingTalkSyncObjectSummary, error) {
	var groups []struct {
		ObjectType string
		Action     string
		Status     string
		Message    string
		Count      int
	}
	if err := s.db.WithContext(ctx).Model(&entmodel.DingTalkSyncLog{}).
		Select("object_type, action, status, message, COUNT(*) AS count").
		Where("task_id = ?", taskId).Group("object_type, action, status, message").Order("object_type").Scan(&groups).Error; err != nil {
		return nil, err
	}
	summary := []DingTalkSyncObjectSummary{
		{ObjectType: constant.DingTalkSyncObjectDepartment},
		{ObjectType: constant.DingTalkSyncObjectUser},
		{ObjectType: constant.DingTalkSyncObjectMembership},
		{ObjectType: constant.DingTalkSyncObjectOwner},
		{ObjectType: constant.DingTalkSyncObjectConflict},
	}
	indices := make(map[string]int, len(summary))
	for i := range summary {
		indices[summary[i].ObjectType] = i
	}
	for _, group := range groups {
		index, ok := indices[group.ObjectType]
		if !ok {
			index = len(summary)
			indices[group.ObjectType] = index
			summary = append(summary, DingTalkSyncObjectSummary{ObjectType: group.ObjectType})
		}
		item := &summary[index]
		switch {
		case group.Status == constant.DingTalkSyncLogStatusFailed || group.Action == constant.DingTalkSyncLogActionFailed:
			item.Failed += group.Count
		case group.Action == constant.DingTalkSyncLogActionCreated:
			item.Created += group.Count
		case group.Action == constant.DingTalkSyncLogActionUpdated:
			item.Updated += group.Count
		case group.Action == constant.DingTalkSyncLogActionDisabled:
			item.Disabled += group.Count
		case group.Action == constant.DingTalkSyncLogActionSkipped && strings.HasSuffix(group.Message, "_unchanged"):
			item.Unchanged += group.Count
		default:
			item.Skipped += group.Count
		}
	}
	return summary, nil
}

func (s *DingTalkSyncService) enrichLogObjectNames(ctx context.Context, items []DingTalkSyncLogItem) error {
	if len(items) == 0 {
		return nil
	}
	type objectKey struct {
		tenantId   int
		externalId string
	}
	var tenantIds []int
	var departmentIds, externalUserIds []string
	var userIds []int
	for _, item := range items {
		tenantIds = append(tenantIds, item.TenantId)
		if item.ObjectExternalId == "" {
			continue
		}
		if item.ObjectType == constant.DingTalkSyncObjectDepartment || item.Message == "department_users_failed" {
			departmentIds = append(departmentIds, item.ObjectExternalId)
			continue
		}
		if item.ObjectType == constant.DingTalkSyncObjectOwner && (item.Message == "owner_fact_inactivated" || item.Message == "owner_fact_disable_failed") {
			if userId, err := strconv.Atoi(item.ObjectExternalId); err == nil && userId > 0 {
				userIds = append(userIds, userId)
			}
			continue
		}
		switch item.ObjectType {
		case constant.DingTalkSyncObjectUser, constant.DingTalkSyncObjectMembership, constant.DingTalkSyncObjectOwner, constant.DingTalkSyncObjectConflict:
			externalUserIds = append(externalUserIds, item.ObjectExternalId)
		}
	}
	departmentNames := make(map[objectKey]string)
	if len(departmentIds) > 0 {
		var departments []entmodel.Department
		if err := s.db.WithContext(ctx).Select("tenant_id", "external_id", "name").Where("tenant_id IN ? AND source_type = ? AND external_id IN ?", tenantIds, constant.DepartmentSourceTypeDingTalk, departmentIds).Find(&departments).Error; err != nil {
			return err
		}
		for _, department := range departments {
			departmentNames[objectKey{department.TenantId, department.ExternalId}] = department.Name
		}
	}
	identityUsers := make(map[objectKey]int)
	ambiguousIdentities := make(map[objectKey]bool)
	conflictNames := make(map[objectKey]string)
	if len(externalUserIds) > 0 {
		var identities []entmodel.DingTalkIdentity
		if err := s.db.WithContext(ctx).Select("tenant_id", "external_user_id", "user_id").Where("tenant_id IN ? AND external_user_id IN ?", tenantIds, externalUserIds).Find(&identities).Error; err != nil {
			return err
		}
		for _, identity := range identities {
			key := objectKey{identity.TenantId, identity.ExternalUserId}
			if userId, exists := identityUsers[key]; exists && userId != identity.UserId {
				ambiguousIdentities[key] = true
			}
			identityUsers[key] = identity.UserId
			userIds = append(userIds, identity.UserId)
		}
		var conflicts []entmodel.DingTalkSyncConflict
		if err := s.db.WithContext(ctx).Select("tenant_id", "external_user_id", "name").Where("tenant_id IN ? AND external_user_id IN ?", tenantIds, externalUserIds).Order("updated_at DESC").Order("id DESC").Find(&conflicts).Error; err != nil {
			return err
		}
		for _, conflict := range conflicts {
			key := objectKey{conflict.TenantId, conflict.ExternalUserId}
			if conflictNames[key] == "" {
				conflictNames[key] = conflict.Name
			}
		}
	}
	userNames := make(map[int]string)
	if len(userIds) > 0 {
		var users []model.User
		if err := s.db.WithContext(ctx).Select("id", "display_name", "username").Where("id IN ?", userIds).Find(&users).Error; err != nil {
			return err
		}
		for _, user := range users {
			userNames[user.Id] = firstNonEmpty(user.DisplayName, user.Username)
		}
	}
	for i := range items {
		item := &items[i]
		if item.ObjectExternalId == "" {
			continue
		}
		key := objectKey{item.TenantId, item.ObjectExternalId}
		if item.ObjectType == constant.DingTalkSyncObjectDepartment || item.Message == "department_users_failed" {
			item.ObjectName = departmentNames[key]
		} else if item.ObjectType == constant.DingTalkSyncObjectOwner && (item.Message == "owner_fact_inactivated" || item.Message == "owner_fact_disable_failed") {
			userId, _ := strconv.Atoi(item.ObjectExternalId)
			item.ObjectName = userNames[userId]
		} else if item.ObjectType == constant.DingTalkSyncObjectUser || item.ObjectType == constant.DingTalkSyncObjectMembership || item.ObjectType == constant.DingTalkSyncObjectOwner || item.ObjectType == constant.DingTalkSyncObjectConflict {
			if !ambiguousIdentities[key] {
				item.ObjectName = firstNonEmpty(userNames[identityUsers[key]], conflictNames[key])
			}
		}
	}
	return nil
}

func mapDingTalkSyncConflict(conflict entmodel.DingTalkSyncConflict) DingTalkSyncConflictItem {
	return DingTalkSyncConflictItem(conflict)
}
