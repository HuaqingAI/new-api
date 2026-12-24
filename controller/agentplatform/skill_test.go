package agentplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoagentplatform "github.com/QuantumNous/new-api/dto/agentplatform"
	"github.com/QuantumNous/new-api/model"
	apmodel "github.com/QuantumNous/new-api/model/agentplatform"
	apservice "github.com/QuantumNous/new-api/service/agentplatform"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type skillAPIResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func setupSkillControllerTest(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, apmodel.Migrate(db))

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 999)
		c.Set("role", common.RoleAdminUser)
		c.Next()
	})
	router.GET("/api/agent-platform/skills", ListSkills)
	router.POST("/api/agent-platform/skills", CreateSkill)
	router.GET("/api/agent-platform/skills/:id", GetSkill)
	router.PUT("/api/agent-platform/skills/:id", UpdateSkill)
	router.GET("/api/agent-platform/skills/:id/package/download", DownloadSkillPackage)
	return router, db
}

func performSkillRequest(t *testing.T, router *gin.Engine, method string, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	var err error
	if body != nil {
		payload, err = common.Marshal(body)
		require.NoError(t, err)
	}
	req := httptest.NewRequest(method, target, bytes.NewReader(payload))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func decodeSkillAPIResponse(t *testing.T, recorder *httptest.ResponseRecorder) skillAPIResponse {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code)
	var response skillAPIResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func TestSkillAPIWorkflow(t *testing.T) {
	router, _ := setupSkillControllerTest(t)

	create := performSkillRequest(t, router, http.MethodPost, "/api/agent-platform/skills", dtoagentplatform.CreateSkillRequest{
		DisplayName: "Skill A",
		OwnerUserId: 100,
	})
	createResp := decodeSkillAPIResponse(t, create)
	require.True(t, createResp.Success, createResp.Message)

	var created dtoagentplatform.SkillItem
	require.NoError(t, common.Unmarshal(createResp.Data, &created))
	require.Equal(t, apmodel.ResourceTypeSkill, created.ResourceType)

	list := performSkillRequest(t, router, http.MethodGet, "/api/agent-platform/skills", nil)
	listResp := decodeSkillAPIResponse(t, list)
	require.True(t, listResp.Success, listResp.Message)

	var listData dtoagentplatform.SkillListResponse
	require.NoError(t, common.Unmarshal(listResp.Data, &listData))
	require.Equal(t, 1, listData.Total)

	update := performSkillRequest(t, router, http.MethodPut, "/api/agent-platform/skills/"+created.ResourceId, dtoagentplatform.UpdateSkillRequest{
		DisplayName: "Skill A V2",
	})
	updateResp := decodeSkillAPIResponse(t, update)
	require.True(t, updateResp.Success, updateResp.Message)
}

type skillDownloadArtifactStore struct {
	apservice.ArtifactStore
	url string
}

func (s skillDownloadArtifactStore) PresignGet(context.Context, apservice.ArtifactRef, time.Duration) (apservice.PresignedArtifact, error) {
	return apservice.PresignedArtifact{URL: s.url}, nil
}

func TestSkillPackageDownload(t *testing.T) {
	router, db := setupSkillControllerTest(t)
	const signedURL = "https://objects.example.test/skills/package.zip?signature=test-signature"
	t.Cleanup(apservice.SetArtifactStoreForTest(skillDownloadArtifactStore{url: signedURL}))
	require.NoError(t, db.Create(&apmodel.SkillDef{
		ResourceId: "res_downloadable_skill",
		FileName:   "package.zip",
		FilePath:   "oss://test-bucket/skills/package.zip",
		Sha256:     "test-sha256",
		SizeBytes:  128,
	}).Error)

	for _, tc := range []struct {
		name       string
		query      string
		wantStatus int
	}{
		{name: "default redirect remains compatible", wantStatus: http.StatusFound},
		{name: "explicit redirect remains compatible", query: "?redirect=true", wantStatus: http.StatusFound},
		{name: "disabled redirect returns the signed URL as JSON", query: "?redirect=false", wantStatus: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := performSkillRequest(t, router, http.MethodGet,
				"/api/agent-platform/skills/res_downloadable_skill/package/download"+tc.query, nil)
			require.Equal(t, tc.wantStatus, response.Code)
			assert.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
			if tc.wantStatus == http.StatusFound {
				assert.Equal(t, signedURL, response.Header().Get("Location"))
				return
			}
			payload := decodeSkillAPIResponse(t, response)
			require.True(t, payload.Success, payload.Message)
			var data struct {
				URL string `json:"url"`
			}
			require.NoError(t, common.Unmarshal(payload.Data, &data))
			assert.Equal(t, signedURL, data.URL)
			assert.Empty(t, response.Header().Get("Location"))
		})
	}

	t.Run("a missing package does not return a download URL", func(t *testing.T) {
		response := performSkillRequest(t, router, http.MethodGet,
			"/api/agent-platform/skills/res_missing_skill/package/download?redirect=false", nil)
		payload := decodeSkillAPIResponse(t, response)
		assert.False(t, payload.Success)
		assert.Equal(t, "resource not found", payload.Message)
		assert.Empty(t, response.Header().Get("Location"))
		assert.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
	})
}
