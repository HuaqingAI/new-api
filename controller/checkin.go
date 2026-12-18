package controller

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetCheckinStatus 获取用户签到状态和历史记录
func GetCheckinStatus(c *gin.Context) {
	setting := operation_setting.GetCheckinSetting()
	if !setting.Enabled {
		common.ApiErrorT(c, "Check-in feature is not enabled")
		return
	}
	userId := c.GetInt("id")
	now := time.Now()
	// 获取月份参数，默认为当前月份
	month := c.DefaultQuery("month", now.Format("2006-01"))

	stats, err := model.GetUserCheckinStats(userId, month)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	today := now.Format("2006-01-02")
	quotaAwarded := 0
	quotaAwardedDisplay := ""
	if records, ok := stats["records"].([]model.CheckinRecord); ok {
		for _, record := range records {
			if record.CheckinDate == today {
				quotaAwarded = record.QuotaAwarded
				quotaAwardedDisplay = logger.FormatQuota(quotaAwarded)
				break
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enabled":               setting.Enabled,
			"min_quota":             setting.MinQuota,
			"max_quota":             setting.MaxQuota,
			"stats":                 stats,
			"checkin_date":          today,
			"next_checkin_at":       time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()).Unix(),
			"quota_awarded":         quotaAwarded,
			"quota_awarded_display": quotaAwardedDisplay,
		},
	})
}

// DoCheckin 执行用户签到
func DoCheckin(c *gin.Context) {
	setting := operation_setting.GetCheckinSetting()
	if !setting.Enabled {
		common.ApiErrorT(c, "Check-in feature is not enabled")
		return
	}

	userId := c.GetInt("id")

	checkin, err := model.UserCheckin(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(userId, model.LogTypeSystem, common.NewMessage("Daily check-in, received {{quota}}", map[string]any{"quota": logger.FormatQuota(checkin.QuotaAwarded)}))
	common.ApiSuccessT(c, "Check-in successful", gin.H{
		"quota_awarded":         checkin.QuotaAwarded,
		"checkin_date":          checkin.CheckinDate,
		"quota_awarded_display": logger.FormatQuota(checkin.QuotaAwarded),
	})
}
