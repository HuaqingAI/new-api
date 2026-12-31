package enterprise

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	"gorm.io/gorm"
)

type GovernanceNotificationDispatchService struct {
	db     *gorm.DB
	now    func() time.Time
	client *DingTalkClient
}

type GovernanceNotificationDispatchResult struct {
	Processed   int
	Sent        int
	Retried     int
	FinalFailed int
}

func NewGovernanceNotificationDispatchService(db *gorm.DB) *GovernanceNotificationDispatchService {
	if db == nil {
		db = model.DB
	}
	return &GovernanceNotificationDispatchService{
		db:     db,
		now:    time.Now,
		client: NewDingTalkClient(),
	}
}

func NewGovernanceNotificationDispatchServiceForTest(db *gorm.DB, now func() time.Time, client *DingTalkClient) *GovernanceNotificationDispatchService {
	svc := NewGovernanceNotificationDispatchService(db)
	if now != nil {
		svc.now = now
	}
	if client != nil {
		svc.client = client
	}
	return svc
}

func (s *GovernanceNotificationDispatchService) DispatchDueDeliveries(ctx context.Context, limit int) (GovernanceNotificationDispatchResult, error) {
	if s == nil || s.db == nil {
		return GovernanceNotificationDispatchResult{}, nil
	}
	if limit <= 0 {
		limit = 100
	}
	nowUnix := s.now().Unix()
	var deliveries []entmodel.GovernanceNotificationDelivery
	if err := s.db.Where("status IN ? AND next_retry_at <= ?", []string{
		entmodel.GovernanceNotificationStatusPending,
		entmodel.GovernanceNotificationStatusFailed,
	}, nowUnix).Order("next_retry_at ASC, id ASC").Limit(limit).Find(&deliveries).Error; err != nil {
		return GovernanceNotificationDispatchResult{}, err
	}
	result := GovernanceNotificationDispatchResult{}
	// Tokens live only for this dispatch pass and never beyond their provider
	// expiry. Configuration changes cannot reuse another application's token.
	tokens := make(map[int]governanceNotificationToken)
	for _, delivery := range deliveries {
		result.Processed++
		status, err := s.dispatchDelivery(ctx, &delivery, tokens)
		if err != nil {
			return result, err
		}
		switch status {
		case entmodel.GovernanceNotificationStatusSent, entmodel.GovernanceNotificationStatusResent:
			result.Sent++
		case entmodel.GovernanceNotificationStatusFailed:
			result.Retried++
		case entmodel.GovernanceNotificationStatusFinalFailed:
			result.FinalFailed++
		}
	}
	return result, nil
}

type governanceNotificationToken struct {
	appKey    string
	appSecret string
	value     string
	expiresAt time.Time
}

type governanceNotificationConfigurationError struct {
	reason string
}

func (e *governanceNotificationConfigurationError) Error() string {
	return e.reason
}

func (s *GovernanceNotificationDispatchService) dispatchDelivery(ctx context.Context, delivery *entmodel.GovernanceNotificationDelivery, tokens map[int]governanceNotificationToken) (string, error) {
	nowUnix := s.now().Unix()
	trace, err := delivery.ParsedTracePayload()
	if err != nil {
		return "", err
	}
	config, identity, _, err := s.resolveDingTalkRecipient(delivery.TenantId, delivery.RecipientUserId)
	if err != nil {
		var configurationError *governanceNotificationConfigurationError
		if errors.As(err, &configurationError) {
			return s.markDeliveryConfigurationFailure(delivery, nowUnix, err)
		}
		return "", err
	}
	trace, err = NewGovernanceNotificationService(s.db).prepareNotificationTrace(delivery, trace)
	if err != nil {
		return "", err
	}
	content := buildGovernanceNotificationPayload(delivery, trace)
	delivery.AttemptCount++
	delivery.LastAttemptAt = nowUnix
	cached, ok := tokens[delivery.TenantId]
	if !ok || cached.appKey != config.AppKey || cached.appSecret != config.AppSecret || !s.now().Before(cached.expiresAt) {
		token, err := s.client.GetRobotAccessToken(ctx, config.AppKey, config.AppSecret)
		if err != nil {
			return s.markDeliverySendFailure(delivery, nowUnix, err)
		}
		ttl := time.Duration(min(token.ExpiresIn, int64(24*60*60))) * time.Second
		cached = governanceNotificationToken{
			appKey: config.AppKey, appSecret: config.AppSecret, value: token.AccessToken,
			expiresAt: s.now().Add(ttl - min(30*time.Second, ttl/10)),
		}
		tokens[delivery.TenantId] = cached
	}
	processQueryKey, sendErr := s.client.SendRobotDirectMessage(ctx, cached.value, config.RobotCode, identity.ExternalUserId, content)
	if sendErr == nil {
		if trace == nil {
			trace = &entmodel.GovernanceNotificationTracePayload{}
		}
		trace.ProcessQueryKey = processQueryKey
		if err := delivery.SetTracePayload(trace); err != nil {
			return "", err
		}
		nextStatus := entmodel.GovernanceNotificationStatusSent
		if delivery.AttemptCount > 1 || delivery.TriggerSource == entmodel.GovernanceNotificationTriggerManual {
			nextStatus = entmodel.GovernanceNotificationStatusResent
		}
		return nextStatus, s.db.Model(delivery).Updates(map[string]any{
			"status":          nextStatus,
			"attempt_count":   delivery.AttemptCount,
			"last_attempt_at": delivery.LastAttemptAt,
			"sent_at":         nowUnix,
			"error_reason":    "",
			"trace_payload":   delivery.TracePayload,
			"updated_at":      nowUnix,
		}).Error
	}
	return s.markDeliverySendFailure(delivery, nowUnix, sendErr)
}

func (s *GovernanceNotificationDispatchService) resolveDingTalkRecipient(tenantId int, userId int) (entmodel.DingTalkConfig, entmodel.DingTalkIdentity, model.User, error) {
	var config entmodel.DingTalkConfig
	var identity entmodel.DingTalkIdentity
	var user model.User
	err := s.db.Where("tenant_id = ?", tenantId).First(&config).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return config, identity, user, &governanceNotificationConfigurationError{"DingTalk application robot notifications are not configured."}
	}
	if err != nil {
		return config, identity, user, err
	}
	if !config.NotificationEnabled {
		return config, identity, user, &governanceNotificationConfigurationError{"DingTalk application robot notifications are disabled."}
	}
	if strings.TrimSpace(config.CorpId) == "" || strings.TrimSpace(config.AppKey) == "" || strings.TrimSpace(config.AppSecret) == "" || strings.TrimSpace(config.RobotCode) == "" {
		return config, identity, user, &governanceNotificationConfigurationError{"DingTalk application robot notification credentials are incomplete."}
	}
	if userId <= 0 {
		return config, identity, user, &governanceNotificationConfigurationError{"DingTalk notification recipient is not configured."}
	}
	err = s.db.Where("tenant_id = ? AND corp_id = ? AND user_id = ? AND status = ?", tenantId, config.CorpId, userId, DingTalkIdentityStatusActive).First(&identity).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && strings.TrimSpace(identity.ExternalUserId) == "") {
		return config, identity, user, &governanceNotificationConfigurationError{"DingTalk notification recipient has no active identity in this enterprise."}
	}
	if err != nil {
		return config, identity, user, err
	}
	err = s.db.Select("id", "status", "setting").Where("id = ?", userId).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && user.Status != common.UserStatusEnabled) {
		return config, identity, user, &governanceNotificationConfigurationError{"DingTalk notification recipient account is unavailable."}
	}
	return config, identity, user, err
}

func (s *GovernanceNotificationDispatchService) markDeliveryConfigurationFailure(delivery *entmodel.GovernanceNotificationDelivery, nowUnix int64, reason error) (string, error) {
	errorReason := "DingTalk application robot notifications are not configured."
	var configurationError *governanceNotificationConfigurationError
	if errors.As(reason, &configurationError) {
		errorReason = configurationError.reason
	}
	return entmodel.GovernanceNotificationStatusUnconfigured, s.db.Model(delivery).Updates(map[string]any{
		"status":          entmodel.GovernanceNotificationStatusUnconfigured,
		"last_attempt_at": int64(0),
		"next_retry_at":   int64(0),
		"final_failed_at": int64(0),
		"error_reason":    errorReason,
		"updated_at":      nowUnix,
	}).Error
}

func (s *GovernanceNotificationDispatchService) markDeliverySendFailure(delivery *entmodel.GovernanceNotificationDelivery, nowUnix int64, sendErr error) (string, error) {
	errorReason := "DingTalk robot message request failed."
	if apiError, ok := dingTalkAPIError(sendErr); ok {
		errorReason = apiError.Summary
	}
	nextStatus := entmodel.GovernanceNotificationStatusFailed
	nextRetryAt := nowUnix
	finalFailedAt := int64(0)
	if delivery.AttemptCount >= delivery.MaxAttempts {
		nextStatus = entmodel.GovernanceNotificationStatusFinalFailed
		nextRetryAt = 0
		finalFailedAt = nowUnix
	} else {
		nextRetryAt = nowUnix + retryBackoffSecondsForAttempt(delivery.AttemptCount)
	}
	return nextStatus, s.db.Model(delivery).Updates(map[string]any{
		"status":          nextStatus,
		"attempt_count":   delivery.AttemptCount,
		"last_attempt_at": delivery.LastAttemptAt,
		"next_retry_at":   nextRetryAt,
		"final_failed_at": finalFailedAt,
		"error_reason":    errorReason,
		"updated_at":      nowUnix,
	}).Error
}

func buildGovernanceNotificationPayload(delivery *entmodel.GovernanceNotificationDelivery, trace *entmodel.GovernanceNotificationTracePayload) string {
	if trace == nil {
		trace = &entmodel.GovernanceNotificationTracePayload{}
	}
	key := i18n.MsgEnterpriseGovernanceNotificationAction
	actionKey := i18n.MsgEnterpriseGovernanceNotificationAllocationCreated
	switch delivery.ActionType {
	case GovernanceActionQuotaRequestSubmitted:
		key = i18n.MsgEnterpriseGovernanceNotificationSubmitted
	case GovernanceActionQuotaRequestApproved:
		key = i18n.MsgEnterpriseGovernanceNotificationApproved
	case GovernanceActionQuotaRequestRejected:
		key = i18n.MsgEnterpriseGovernanceNotificationRejected
	case GovernanceActionAllocationCreated:
		key = i18n.MsgEnterpriseGovernanceNotificationWalletCreated
	case GovernanceActionAllocationReclaim:
		key = i18n.MsgEnterpriseGovernanceNotificationWalletReclaimed
		actionKey = i18n.MsgEnterpriseGovernanceNotificationAllocationReclaim
	case GovernanceActionAllocationCancel:
		key = i18n.MsgEnterpriseGovernanceNotificationWalletCancelled
		actionKey = i18n.MsgEnterpriseGovernanceNotificationAllocationCancel
	case GovernanceActionAllocationRevoke:
		key = i18n.MsgEnterpriseGovernanceNotificationWalletRevoked
		actionKey = i18n.MsgEnterpriseGovernanceNotificationAllocationRevoke
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		location = time.FixedZone("Asia/Shanghai", 8*60*60)
	}
	reason := strings.TrimSpace(trace.Summary)
	if delivery.ActionType == GovernanceActionQuotaRequestApproved {
		// Workspace clients stored their localized default as the approval
		// reason. It repeats the result and is not an actual approval note.
		defaultReasons := []string{
			"Approved in workspace",
			i18n.Translate(i18n.LangZhCN, i18n.MsgEnterpriseGovernanceNotificationWorkspaceApproved),
			i18n.Translate(i18n.LangZhTW, i18n.MsgEnterpriseGovernanceNotificationWorkspaceApproved),
			"已在工作區核准",
			"Approuvé dans l'espace de travail",
			"ワークスペースで承認済み",
			"Одобрено в рабочем пространстве",
			"Đã phê duyệt trong không gian làm việc",
		}
		if slices.Contains(defaultReasons, reason) {
			reason = ""
		}
	} else if reason == "Rejected in workspace" {
		reason = i18n.Translate(i18n.LangZhCN, i18n.MsgEnterpriseGovernanceNotificationWorkspaceRejected)
	}
	committedQuota := trace.CommittedQuota
	if delivery.ActionType == GovernanceActionAllocationCreated && committedQuota == 0 && trace.QuotaDelta > 0 {
		committedQuota = trace.QuotaDelta
	}
	reclaimedQuota := int64(0)
	if trace.QuotaDelta < 0 {
		reclaimedQuota = -trace.QuotaDelta
	}
	return i18n.Translate(i18n.LangZhCN, key, map[string]any{
		"Action":         i18n.Translate(i18n.LangZhCN, actionKey),
		"Department":     trace.DepartmentName,
		"Member":         firstNonEmptyGovernance(trace.TargetDisplayName, trace.TargetUsername),
		"CommittedQuota": formatDisplayQuota(committedQuota),
		"ReclaimedQuota": formatDisplayQuota(reclaimedQuota),
		"RequestedQuota": formatDisplayQuota(trace.RequestedQuota), "ApprovedQuota": formatDisplayQuota(trace.ApprovedQuota),
		"QuotaDelta": formatDisplayQuota(trace.QuotaDelta), "Reason": reason,
		"OccurredAt": time.Unix(trace.OccurredAt, 0).In(location).Format("2006-01-02 15:04:05"),
	})
}
