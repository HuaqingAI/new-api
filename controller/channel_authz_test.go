package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelHasSensitiveChanges(t *testing.T) {
	baseURL := "https://api.example.com"
	headerOverride := `{"Authorization":"Bearer {api_key}"}`
	origin := &model.Channel{
		Type:           1,
		Key:            "old-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
		Models:         "gpt-4o",
		Group:          "default",
	}

	t.Run("non-sensitive routing fields", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Models = "gpt-4o,gpt-4o-mini"
		updated.Group = "vip"

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"models": updated.Models,
			"group":  updated.Group,
		}))
	})

	t.Run("key change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"key": updated.Key}))
	})

	t.Run("base url change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newBaseURL := "https://leak.example.com"
		updated.BaseURL = &newBaseURL

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"base_url": newBaseURL}))
	})

	t.Run("header override change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newHeaderOverride := `{"X-Key":"{api_key}"}`
		updated.HeaderOverride = &newHeaderOverride

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"header_override": newHeaderOverride}))
	})

	t.Run("omitted sensitive fields do not use zero values", func(t *testing.T) {
		updated := PatchChannel{}
		updated.Id = origin.Id
		updated.Priority = origin.Priority

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"priority": 10}))
	})

	t.Run("unknown field fails closed", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"future_secret_field": "x"}))
	})

	t.Run("status is operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Status = common.ChannelStatusManuallyDisabled

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"status": updated.Status}))
	})

	t.Run("read-only fields are ignored by sensitivity check", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Balance = 99
		updated.UsedQuota = 100
		updated.ResponseTime = 200
		updated.CostMode = model.CostModeSubscription

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"balance":       updated.Balance,
			"used_quota":    updated.UsedQuota,
			"response_time": updated.ResponseTime,
			"cost_mode":     updated.CostMode,
		}))
	})
}

func TestClearChannelReadOnlyFields(t *testing.T) {
	channel := PatchChannel{Channel: model.Channel{
		CreatedTime:        11,
		TestTime:           22,
		ResponseTime:       33,
		Balance:            44.5,
		BalanceUpdatedTime: 55,
		UsedQuota:          66,
		CostMode:           model.CostModeSubscription,
		Models:             "gpt-4o",
		Group:              "default",
	}}

	clearChannelReadOnlyFields(&channel, map[string]any{
		"created_time":         channel.CreatedTime,
		"test_time":            channel.TestTime,
		"response_time":        channel.ResponseTime,
		"balance":              channel.Balance,
		"balance_updated_time": channel.BalanceUpdatedTime,
		"used_quota":           channel.UsedQuota,
		"cost_mode":            channel.CostMode,
		"models":               channel.Models,
		"group":                channel.Group,
	})

	assert.Zero(t, channel.CreatedTime)
	assert.Zero(t, channel.TestTime)
	assert.Zero(t, channel.ResponseTime)
	assert.Zero(t, channel.Balance)
	assert.Zero(t, channel.BalanceUpdatedTime)
	assert.Zero(t, channel.UsedQuota)
	assert.Empty(t, channel.CostMode)
	assert.Equal(t, "gpt-4o", channel.Models)
	assert.Equal(t, "default", channel.Group)
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		bytes.NewBufferString(`{"id":1,"status":2}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
}

func TestChannelStatusValidation(t *testing.T) {
	assert.True(t, isManageableChannelStatus(common.ChannelStatusEnabled))
	assert.True(t, isManageableChannelStatus(common.ChannelStatusManuallyDisabled))
	assert.False(t, isManageableChannelStatus(common.ChannelStatusAutoDisabled))
	assert.False(t, isManageableChannelStatus(0))
}

// TestChannelFieldsAreClassified guards the fail-closed sensitivity check: every
// JSON field of PatchChannel (including the embedded model.Channel) must be listed
// in channelSensitiveFields, channelNonSensitiveFields, or
// channelOperationalFields. A newly added field that is left unclassified will
// fail this test, forcing a conscious permission decision instead of silently
// defaulting either way.
func TestChannelFieldsAreClassified(t *testing.T) {
	classified := func(name string) bool {
		if _, ok := channelSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelNonSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelOperationalFields[name]; ok {
			return true
		}
		_, ok := channelReadOnlyFields[name]
		return ok
	}

	var collect func(rt reflect.Type) []string
	collect = func(rt reflect.Type) []string {
		var names []string
		for i := 0; i < rt.NumField(); i++ {
			field := rt.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				names = append(names, collect(field.Type)...)
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			names = append(names, name)
		}
		return names
	}

	for _, name := range collect(reflect.TypeFor[PatchChannel]()) {
		assert.Truef(t, classified(name),
			"channel field %q is not classified; add it to channelSensitiveFields, channelNonSensitiveFields, channelOperationalFields, or channelReadOnlyFields in channel_authz.go", name)
	}
}

func TestChannelResponsesIncludeCurrentCostMode(t *testing.T) {
	rootID := setupChannelCreateTest(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.ChannelCostPolicy{}, &model.SystemTask{}))
	assert.False(t, db.Migrator().HasColumn(&model.Channel{}, "cost_mode"))
	const group, tag = "cost-metadata-contract", "cost-mode-tag"
	channels := make([]model.Channel, 8)
	for i := range channels {
		channels[i] = model.Channel{Name: fmt.Sprintf("cost-mode-%d", i), Type: 1, Key: "sk-cost-metadata-secret", Models: "test-model", Group: group, Tag: common.GetPointer(tag)}
	}
	require.NoError(t, db.Create(&channels).Error)
	ids := make([]int, len(channels))
	for i := range channels {
		ids[i] = channels[i].Id
	}
	t.Cleanup(func() {
		require.NoError(t, db.Where("channel_id IN ?", ids).Delete(&model.ChannelCostPolicy{}).Error)
		_, err := model.BatchDeleteChannels(ids)
		require.NoError(t, err)
	})
	at := time.Now().Unix()
	future := at + 86400
	policies := []model.ChannelCostPolicy{
		{ChannelID: ids[1], CostMode: model.CostModeSubscription, EffectiveFrom: at, RecordStatus: "active"},
		{ChannelID: ids[2], CostMode: model.CostModeSubscription, EffectiveFrom: at - 86400, EffectiveTo: &at, RecordStatus: "active"},
		{ChannelID: ids[3], CostMode: model.CostModeSubscription, EffectiveFrom: future, RecordStatus: "active"},
		{ChannelID: ids[4], CostMode: model.CostModeSubscription, EffectiveFrom: at - 86400, RecordStatus: "superseded"},
		{ChannelID: ids[5], CostMode: model.CostModeSubscription, EffectiveFrom: at - 86400, EffectiveTo: &at, RecordStatus: "active"},
		{ChannelID: ids[5], CostMode: model.CostModeMetered, EffectiveFrom: at, RecordStatus: "active"},
		{ChannelID: ids[6], CostMode: model.CostModeSubscription, EffectiveFrom: at - 86400, EffectiveTo: &future, RecordStatus: "active"},
		{ChannelID: ids[6], CostMode: model.CostModeMetered, EffectiveFrom: future, RecordStatus: "active"},
		{ChannelID: ids[7], CostMode: model.CostModeMetered, EffectiveFrom: at - 86400, RecordStatus: "active"},
	}
	require.NoError(t, db.Create(&policies).Error)
	want := make(map[int]string, len(ids))
	for _, id := range ids {
		want[id] = model.CostModeMetered
	}
	want[ids[1]], want[ids[6]] = model.CostModeSubscription, model.CostModeSubscription
	queries := 0
	const callback = "test:channel-cost-mode-query"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "channel_cost_policies" {
			queries++
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(callback)) })
	modes, err := model.LoadChannelCostModes(db, ids, at)
	require.NoError(t, err)
	assert.Equal(t, want, modes)
	assert.Equal(t, 1, queries, "one policy read for all channels")
	before, err := model.LoadChannelCostModes(db, ids, at-1)
	require.NoError(t, err)
	assert.Equal(t, model.CostModeMetered, before[ids[1]], "a policy is absent before its start")
	assert.Equal(t, model.CostModeSubscription, before[ids[2]], "a policy remains effective before its exclusive end")
	assert.Equal(t, model.CostModeSubscription, before[ids[5]])
	after, err := model.LoadChannelCostModes(db, ids, future)
	require.NoError(t, err)
	assert.Equal(t, model.CostModeSubscription, after[ids[3]], "future subscription becomes effective at its start")
	assert.Equal(t, model.CostModeMetered, after[ids[6]], "the next policy replaces subscription exactly at the boundary")
	queries = 0
	empty, err := model.LoadChannelCostModes(db, nil, at)
	require.NoError(t, err)
	assert.Empty(t, empty)
	assert.Zero(t, queries)

	for _, tc := range []struct {
		name    string
		path    string
		handler gin.HandlerFunc
		detail  bool
	}{
		{"list", "/api/channel/?group=" + group, GetAllChannels, false},
		{"tag list", "/api/channel/?group=" + group + "&tag_mode=true", GetAllChannels, false},
		{"search", "/api/channel/search?group=" + group + "&keyword=cost-mode", SearchChannels, false},
		{"tag search", "/api/channel/search?group=" + group + "&keyword=cost-mode&tag_mode=true", SearchChannels, false},
		{"detail", fmt.Sprintf("/api/channel/%d", ids[1]), GetChannel, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, tc.path, nil)
			ctx.Set("id", rootID)
			ctx.Set("role", common.RoleAdminUser)
			if tc.detail {
				ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(ids[1])}}
			}
			queries = 0
			tc.handler(ctx)
			require.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success, recorder.Body.String())
			assert.Equal(t, 1, queries, "cost metadata must use a single batch read")
			items := []any{response.Data}
			if !tc.detail {
				require.Contains(t, response.Data, "items")
				items = response.Data["items"].([]any)
				require.Len(t, items, len(channels))
			}
			for _, item := range items {
				channel := item.(map[string]any)
				id := int(channel["id"].(float64))
				assert.Equal(t, want[id], channel["cost_mode"])
				assert.Empty(t, channel["key"])
				assert.NotContains(t, channel, "subscription_resource_id")
				assert.NotContains(t, channel, "monthly_amount_usd")
			}
			assert.NotContains(t, recorder.Body.String(), "sk-cost-metadata-secret")
		})
	}

	// An ordinary routing edit may echo the response field. A forged value must
	// neither require sensitive-write permission nor change the cost policy.
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", rootID)
	ctx.Set("role", common.RoleAdminUser)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/", strings.NewReader(fmt.Sprintf(`{"id":%d,"name":"cost-mode-edited","cost_mode":"metered"}`, ids[1])))
	UpdateChannel(ctx)
	var edited struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &edited))
	require.True(t, edited.Success, recorder.Body.String())
	modes, err = model.LoadChannelCostModes(db, []int{ids[1]}, at)
	require.NoError(t, err)
	assert.Equal(t, model.CostModeSubscription, modes[ids[1]])
}
