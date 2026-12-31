package controller

import (
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type costResourceResponse struct {
	model.SubscriptionCostResource
	MonthlyAmountUSD string `json:"monthly_amount_usd"`
}

func costResourceView(resource model.SubscriptionCostResource) costResourceResponse {
	return costResourceResponse{resource, model.FormatCostAmount(resource.MonthlyAmountUSDMicros)}
}

type costPeriodResponse struct {
	model.SubscriptionCostPeriod
	PeriodStartDate string `json:"period_start_date"`
	PeriodEndDate   string `json:"period_end_date"`
	AmountUSD       string `json:"amount_usd"`
}

func costPeriodView(period model.SubscriptionCostPeriod) costPeriodResponse {
	return costPeriodResponse{period, model.FormatCostDate(period.PeriodStart), model.FormatCostDate(period.PeriodEnd), model.FormatCostAmount(period.AmountUSDMicros)}
}

type costPolicyResponse struct {
	model.ChannelCostPolicy
	EffectiveFromDate string  `json:"effective_from_date"`
	EffectiveToDate   *string `json:"effective_to_date"`
}

func costPolicyView(policy model.ChannelCostPolicy) costPolicyResponse {
	result := costPolicyResponse{ChannelCostPolicy: policy, EffectiveFromDate: model.FormatCostDate(policy.EffectiveFrom)}
	if policy.EffectiveTo != nil {
		value := model.FormatCostDate(*policy.EffectiveTo)
		result.EffectiveToDate = &value
	}
	return result
}

func costAPIError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrCostInvalid), errors.Is(err, model.ErrCostConflict), errors.Is(err, model.ErrCostPeriodOverlap):
		common.ApiErrorT(c, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		common.ApiErrorT(c, "Cost configuration was not found.")
	default:
		common.SysError(common.LogText("cost configuration operation failed: %s", err.Error()))
		common.ApiErrorT(c, "Failed to load cost configuration.")
	}
}

func costPathID(c *gin.Context, key string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(key), 10, 64)
	if err != nil || id <= 0 {
		costAPIError(c, model.ErrCostInvalid)
		return 0, false
	}
	return id, true
}

func costPage(c *gin.Context) (int, int, bool) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, sizeErr := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if err != nil || sizeErr != nil || page < 1 || page > 1_000_000 || size < 1 || size > 200 {
		costAPIError(c, model.ErrCostInvalid)
		return 0, 0, false
	}
	return page, size, true
}

func costAudit(c *gin.Context, action string, before, after any) {
	model.RecordAuditLog(c, model.AuditLog{
		UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation,
		Action: action, Success: true, Content: action,
		Other: model.AuditOther{RootInfo: model.AuditFields{"before": before, "after": after}},
	})
	common.SetContextKey(c, constant.ContextKeyAuditLogged, true)
}

func GetChannelCostPolicy(c *gin.Context) {
	id, ok := costPathID(c, "id")
	if !ok {
		return
	}
	db := model.DB.WithContext(c.Request.Context())
	var channel model.Channel
	if err := db.Select("id", "name").First(&channel, id).Error; err != nil {
		costAPIError(c, err)
		return
	}
	revision, err := model.GetChannelCostRevision(db, int(id))
	if err != nil {
		costAPIError(c, err)
		return
	}
	var policies []model.ChannelCostPolicy
	if err := db.Where("channel_id = ?", id).Order("effective_from DESC, id DESC").Find(&policies).Error; err != nil {
		costAPIError(c, err)
		return
	}
	canManage := c.GetInt("role") >= common.RoleRootUser
	mode, source := model.CostModeMetered, "default"
	var resourceID *int64
	now := time.Now().Unix()
	history := []costPolicyResponse{}
	for _, policy := range policies {
		if canManage {
			history = append(history, costPolicyView(policy))
		}
		if source == "default" && policy.RecordStatus == "active" && policy.EffectiveFrom <= now && (policy.EffectiveTo == nil || *policy.EffectiveTo > now) {
			mode, source, resourceID = policy.CostMode, "explicit", policy.SubscriptionResourceID
		}
	}
	common.ApiSuccess(c, gin.H{"channel_id": id, "channel_name": channel.Name, "revision": strconv.FormatInt(revision, 10), "cost_mode": mode, "subscription_resource_id": resourceID, "policy_source": source, "can_manage": canManage, "history": history})
}

func PutChannelCostPolicy(c *gin.Context) {
	id, ok := costPathID(c, "id")
	if !ok {
		return
	}
	var input struct {
		ExpectedChannelRevision  string `json:"expected_channel_revision"`
		ExpectedResourceRevision string `json:"expected_resource_revision"`
		CostMode                 string `json:"cost_mode"`
		SubscriptionResourceID   *int64 `json:"subscription_resource_id"`
		EffectiveFromDate        string `json:"effective_from_date"`
	}
	if c.ShouldBindJSON(&input) != nil {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	revision, channelErr := strconv.ParseInt(input.ExpectedChannelRevision, 10, 64)
	var resourceErr error
	resourceRevision := int64(0)
	if input.CostMode == model.CostModeSubscription {
		resourceRevision, resourceErr = strconv.ParseInt(input.ExpectedResourceRevision, 10, 64)
	}
	from, dateErr := model.ParseCostDate(input.EffectiveFromDate)
	if channelErr != nil || resourceErr != nil || dateErr != nil || revision < 0 || resourceRevision < 0 {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	policy := model.ChannelCostPolicy{CostMode: input.CostMode, SubscriptionResourceID: input.SubscriptionResourceID, EffectiveFrom: from}
	if err := model.SaveChannelCostPolicy(model.DB.WithContext(c.Request.Context()), int(id), revision, resourceRevision, policy, c.GetInt("id")); err != nil {
		costAPIError(c, err)
		return
	}
	costAudit(c, "channel.cost_policy.update", nil, policy)
	GetChannelCostPolicy(c)
}

func ListCostResources(c *gin.Context) {
	page, size, ok := costPage(c)
	if !ok {
		return
	}
	db := model.DB.WithContext(c.Request.Context()).Model(&model.SubscriptionCostResource{})
	var total int64
	if err := db.Count(&total).Error; err != nil {
		costAPIError(c, err)
		return
	}
	var resources []model.SubscriptionCostResource
	if err := db.Order("id DESC").Limit(size).Offset((page - 1) * size).Find(&resources).Error; err != nil {
		costAPIError(c, err)
		return
	}
	items := make([]costResourceResponse, 0, len(resources))
	for _, resource := range resources {
		items = append(items, costResourceView(resource))
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}

type costResourcePlanInput struct {
	MonthlyAmountUSD string `json:"monthly_amount_usd"`
	RecurrenceKind   string `json:"recurrence_kind"`
	AnchorDate       string `json:"anchor_date"`
	RecurrenceDays   int    `json:"recurrence_days"`
	AutoRenewPlanned bool   `json:"auto_renew_planned"`
}

func (input costResourcePlanInput) apply(resource *model.SubscriptionCostResource) error {
	amount, err := model.ParseCostAmount(input.MonthlyAmountUSD)
	if err != nil {
		return err
	}
	resource.MonthlyAmountUSDMicros = amount
	resource.RecurrenceKind = input.RecurrenceKind
	resource.AnchorDate = input.AnchorDate
	resource.RecurrenceDays = input.RecurrenceDays
	resource.AutoRenewPlanned = input.AutoRenewPlanned
	return nil
}

func CreateCostResource(c *gin.Context) {
	var input struct {
		Name          string                `json:"name"`
		ProviderCode  string                `json:"provider_code"`
		IdentityKind  string                `json:"identity_kind"`
		IdentityKey   string                `json:"identity_key"`
		InitialPolicy costResourcePlanInput `json:"initial_policy"`
	}
	if c.ShouldBindJSON(&input) != nil {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	resource := model.SubscriptionCostResource{Name: input.Name, ProviderCode: input.ProviderCode, IdentityKind: input.IdentityKind, IdentityKey: input.IdentityKey, Status: "active"}
	if err := input.InitialPolicy.apply(&resource); err != nil {
		costAPIError(c, err)
		return
	}
	saved, err := model.CreateCostResource(model.DB.WithContext(c.Request.Context()), resource, c.GetInt("id"))
	if err != nil {
		costAPIError(c, err)
		return
	}
	costAudit(c, "subscription.cost_resource.create", nil, costResourceView(saved))
	common.ApiSuccess(c, costResourceView(saved))
}

func GetCostResource(c *gin.Context) {
	id, ok := costPathID(c, "resource_id")
	if !ok {
		return
	}
	db := model.DB.WithContext(c.Request.Context())
	var resource model.SubscriptionCostResource
	if err := db.First(&resource, id).Error; err != nil {
		costAPIError(c, err)
		return
	}
	var policies []model.ChannelCostPolicy
	if err := db.Where("subscription_resource_id = ?", id).Order("effective_from DESC, id DESC").Find(&policies).Error; err != nil {
		costAPIError(c, err)
		return
	}
	bindings := make([]costPolicyResponse, 0, len(policies))
	for _, policy := range policies {
		bindings = append(bindings, costPolicyView(policy))
	}
	common.ApiSuccess(c, gin.H{"resource": costResourceView(resource), "bindings": bindings})
}

func UpdateCostResource(c *gin.Context) {
	id, ok := costPathID(c, "resource_id")
	if !ok {
		return
	}
	var input struct {
		ExpectedResourceRevision string `json:"expected_resource_revision"`
		Name                     string `json:"name"`
		Status                   string `json:"status"`
		costResourcePlanInput
	}
	if c.ShouldBindJSON(&input) != nil {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	revision, err := strconv.ParseInt(input.ExpectedResourceRevision, 10, 64)
	if err != nil || revision < 1 {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	before, after, err := model.UpdateCostResource(model.DB.WithContext(c.Request.Context()), id, revision, func(resource *model.SubscriptionCostResource) error {
		if c.FullPath() == "/api/channel-cost-resources/:resource_id/policy" {
			return input.costResourcePlanInput.apply(resource)
		}
		resource.Name, resource.Status = input.Name, input.Status
		if resource.Status == "archived" {
			resource.AutoRenewPlanned = false
		}
		return nil
	})
	if err != nil {
		costAPIError(c, err)
		return
	}
	costAudit(c, "subscription.cost_resource.update", costResourceView(before), costResourceView(after))
	common.ApiSuccess(c, costResourceView(after))
}

func ListCostPeriods(c *gin.Context) {
	id, ok := costPathID(c, "resource_id")
	if !ok {
		return
	}
	page, size, ok := costPage(c)
	if !ok {
		return
	}
	db := model.DB.WithContext(c.Request.Context())
	var resource model.SubscriptionCostResource
	if err := db.First(&resource, id).Error; err != nil {
		costAPIError(c, err)
		return
	}
	query := db.Model(&model.SubscriptionCostPeriod{}).Where("resource_id = ? AND record_status = ?", id, "active")
	var total int64
	if err := query.Count(&total).Error; err != nil {
		costAPIError(c, err)
		return
	}
	var periods []model.SubscriptionCostPeriod
	if err := query.Order("period_start DESC, id DESC").Limit(size).Offset((page - 1) * size).Find(&periods).Error; err != nil {
		costAPIError(c, err)
		return
	}
	items := make([]costPeriodResponse, 0, len(periods))
	for _, period := range periods {
		items = append(items, costPeriodView(period))
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "page": page, "page_size": size, "resource_revision": strconv.FormatInt(resource.Revision, 10)})
}

func SaveCostPeriod(c *gin.Context) {
	id, ok := costPathID(c, "resource_id")
	if !ok {
		return
	}
	periodID := int64(0)
	if c.Param("period_id") != "" {
		periodID, ok = costPathID(c, "period_id")
		if !ok {
			return
		}
	}
	var input struct {
		ExpectedResourceRevision string `json:"expected_resource_revision"`
		PeriodStartDate          string `json:"period_start_date"`
		PeriodEndDate            string `json:"period_end_date"`
		AmountUSD                string `json:"amount_usd"`
		PaymentStatus            string `json:"payment_status"`
		IdempotencyKey           string `json:"idempotency_key"`
		Note                     string `json:"note"`
	}
	if c.ShouldBindJSON(&input) != nil {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	revision, err := strconv.ParseInt(input.ExpectedResourceRevision, 10, 64)
	start, startErr := model.ParseCostDate(input.PeriodStartDate)
	end, endErr := model.ParseCostDate(input.PeriodEndDate)
	amount, amountErr := model.ParseCostAmount(input.AmountUSD)
	if err != nil || startErr != nil || endErr != nil || amountErr != nil || revision < 1 {
		costAPIError(c, model.ErrCostInvalid)
		return
	}
	period := model.SubscriptionCostPeriod{PeriodStart: start, PeriodEnd: end, AmountUSDMicros: amount, PaymentStatus: input.PaymentStatus, Note: input.Note}
	result, err := model.SaveCostPeriod(model.DB.WithContext(c.Request.Context()), id, periodID, revision, period, input.IdempotencyKey, c.GetInt("id"))
	if err != nil {
		costAPIError(c, err)
		return
	}
	var before any
	if result.PreviousPeriod != nil {
		before = costPeriodView(*result.PreviousPeriod)
	}
	costAudit(c, "subscription.cost_period.save", before, costPeriodView(result.Period))
	common.ApiSuccess(c, gin.H{"period": costPeriodView(result.Period), "resource_revision": strconv.FormatInt(result.ResourceRevision, 10)})
}
