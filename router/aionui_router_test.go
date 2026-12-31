package router

import (
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	dtoaionui "github.com/QuantumNous/new-api/dto/aionui"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	serviceaionui "github.com/QuantumNous/new-api/service/aionui"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAionUiRoutesRegisterWithoutConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	api := engine.Group("/api")

	require.NotPanics(t, func() {
		RegisterAionUiRouter(api)
	})
}

func TestAionUiCheckinSharesDailyRewardWithDashboard(t *testing.T) {
	engine, _, rootBearer, adminBearer := setupAionUiModelFilterRouterTest(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.Checkin{}, &model.Log{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&model.Checkin{}, &model.Log{})) })
	setting := operation_setting.GetCheckinSetting()
	originalSetting, originalTurnstile, originalRateLimit := *setting, common.TurnstileCheckEnabled, common.CriticalRateLimitEnable
	t.Cleanup(func() {
		*setting, common.TurnstileCheckEnabled, common.CriticalRateLimitEnable = originalSetting, originalTurnstile, originalRateLimit
		serviceaionui.ResetDesktopAuthServiceForTest()
	})
	*setting = operation_setting.CheckinSetting{Enabled: true, MinQuota: 500000, MaxQuota: 500000}
	common.TurnstileCheckEnabled, common.CriticalRateLimitEnable = false, false
	serviceaionui.ResetDesktopAuthServiceForTest()
	RegisterAionUiRouter(engine.Group("/api"))
	web := engine.Group("/api/user", middleware.UserAuth())
	web.GET("/checkin", controller.GetCheckinStatus)
	web.POST("/checkin", middleware.TurnstileCheck(), controller.DoCheckin)
	const desktopPath, webPath = "/api/aionui/checkin", "/api/user/checkin"

	for _, tc := range []struct {
		name, username, webBearer string
		desktopFirst              bool
	}{
		{name: "desktop blocks dashboard", username: "filter-root", webBearer: rootBearer, desktopFirst: true},
		{name: "dashboard blocks desktop", username: "filter-admin", webBearer: adminBearer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var user model.User
			require.NoError(t, db.Where("username = ?", tc.username).First(&user).Error)
			require.NoError(t, db.Model(&user).Update("email", tc.username+"@example.com").Error)
			user.Email = tc.username + "@example.com"
			code, err := serviceaionui.DefaultDesktopAuthService().IssueCode(&user, "http://127.0.0.1:49152/hth/callback", "checkin-test-state")
			require.NoError(t, err)
			desktop, err := serviceaionui.DefaultDesktopAuthService().ExchangeCode(dtoaionui.DesktopTokenRequest{Code: code, DeviceId: "checkin-test"})
			require.NoError(t, err)

			for _, bearer := range []string{"", "invalid-token", desktop.PersonalAPIKey.Key, tc.webBearer} {
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					response := requestAionUiModelFilter(t, engine, method, desktopPath, bearer, "", nil)
					assert.Equal(t, http.StatusUnauthorized, response.Code)
				}
			}
			require.NoError(t, db.Model(&user).Update("status", common.UserStatusDisabled).Error)
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				response := requestAionUiModelFilter(t, engine, method, desktopPath, desktop.AccessToken, "", nil)
				assert.Equal(t, http.StatusForbidden, response.Code)
			}
			require.NoError(t, db.Model(&user).Update("status", common.UserStatusEnabled).Error)

			var payload struct {
				Success    bool   `json:"success"`
				MessageKey string `json:"message_key"`
				Data       struct {
					CheckinDate         string `json:"checkin_date"`
					NextCheckinAt       int64  `json:"next_checkin_at"`
					QuotaAwarded        int    `json:"quota_awarded"`
					QuotaAwardedDisplay string `json:"quota_awarded_display"`
					Stats               struct {
						CheckedInToday bool `json:"checked_in_today"`
					} `json:"stats"`
				} `json:"data"`
			}
			response := requestAionUiModelFilter(t, engine, http.MethodGet, desktopPath, desktop.AccessToken, "", nil)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			require.True(t, payload.Success, response.Body.String())
			assert.False(t, payload.Data.Stats.CheckedInToday)
			assert.Empty(t, payload.Data.QuotaAwardedDisplay)
			assert.Equal(t, time.Now().Format("2006-01-02"), payload.Data.CheckinDate)
			nextCheckin := time.Unix(payload.Data.NextCheckinAt, 0)
			assert.Equal(t, "00:00:00", nextCheckin.Format("15:04:05"))
			assert.True(t, nextCheckin.After(time.Now()))

			firstPath, firstBearer, secondPath, secondBearer := webPath, tc.webBearer, desktopPath, desktop.AccessToken
			if tc.desktopFirst {
				firstPath, firstBearer, secondPath, secondBearer = desktopPath, desktop.AccessToken, webPath, tc.webBearer
			}
			// A client cannot choose another account or its own reward.
			response = requestAionUiModelFilter(t, engine, http.MethodPost, firstPath+"?user_id=99999", firstBearer, `{"user_id":99999,"quota_awarded":99999999}`, nil)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			require.True(t, payload.Success, response.Body.String())
			assert.Equal(t, 500000, payload.Data.QuotaAwarded)
			assert.Equal(t, logger.FormatQuota(500000), payload.Data.QuotaAwardedDisplay)

			response = requestAionUiModelFilter(t, engine, http.MethodPost, secondPath, secondBearer, "", nil)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			assert.False(t, payload.Success)
			assert.Equal(t, "Already checked in today", payload.MessageKey)
			response = requestAionUiModelFilter(t, engine, http.MethodGet, desktopPath, desktop.AccessToken, "", nil)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			require.True(t, payload.Success)
			assert.True(t, payload.Data.Stats.CheckedInToday)
			assert.Equal(t, 500000, payload.Data.QuotaAwarded)
			assert.Equal(t, logger.FormatQuota(500000), payload.Data.QuotaAwardedDisplay)
			var updated model.User
			require.NoError(t, db.First(&updated, user.Id).Error)
			assert.Equal(t, user.Quota+500000, updated.Quota)
			var records int64
			require.NoError(t, db.Model(&model.Checkin{}).Where("user_id = ?", user.Id).Count(&records).Error)
			assert.EqualValues(t, 1, records)

			setting.Enabled = false
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				response = requestAionUiModelFilter(t, engine, method, desktopPath, desktop.AccessToken, "", nil)
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
				assert.False(t, payload.Success)
				assert.Equal(t, "Check-in feature is not enabled", payload.MessageKey)
			}
			setting.Enabled = true
		})
	}

	t.Run("expired desktop token cannot check in", func(t *testing.T) {
		server := miniredis.RunT(t)
		originalRedis, originalClient := common.RedisEnabled, common.RDB
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		common.RedisEnabled, common.RDB = true, client
		t.Cleanup(func() {
			common.RedisEnabled, common.RDB = originalRedis, originalClient
			require.NoError(t, client.Close())
		})
		var user model.User
		require.NoError(t, db.Where("username = ?", "filter-root").First(&user).Error)
		code, err := serviceaionui.DefaultDesktopAuthService().IssueCode(&user, "http://127.0.0.1:49152/hth/callback", "checkin-expiry-state")
		require.NoError(t, err)
		desktop, err := serviceaionui.DefaultDesktopAuthService().ExchangeCode(dtoaionui.DesktopTokenRequest{Code: code, DeviceId: "expiry-test"})
		require.NoError(t, err)
		server.FastForward(91 * 24 * time.Hour)
		serviceaionui.ResetDesktopAuthServiceForTest()
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			response := requestAionUiModelFilter(t, engine, method, desktopPath, desktop.AccessToken, "", nil)
			assert.Equal(t, http.StatusUnauthorized, response.Code)
		}
	})
}
