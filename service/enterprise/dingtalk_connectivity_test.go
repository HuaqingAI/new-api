package enterprise_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	dtoenterprise "github.com/QuantumNous/new-api/dto/enterprise"
	entmodel "github.com/QuantumNous/new-api/model/enterprise"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDingTalkConnectivitySuccess(t *testing.T) {
	svc := newDingTalkConnectivityTestService(t, dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/gettoken":
			require.Equal(t, "app-key", req.URL.Query().Get("appkey"))
			require.Equal(t, "plain-secret", req.URL.Query().Get("appsecret"))
			return dingTalkJSONResponse(`{"errcode":0,"access_token":"token-secret"}`), nil
		case "/topapi/v2/department/listsub":
			require.Equal(t, "token-secret", req.URL.Query().Get("access_token"))
			return dingTalkJSONResponse(`{"errcode":0,"result":[{"dept_id":1}]}`), nil
		default:
			return dingTalkStatusResponse(http.StatusNotFound, `{}`), nil
		}
	}))

	result, err := svc.Test(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, dtoenterprise.DingTalkConnectivityAuthSuccess, result.Code)
	require.Equal(t, "address_book_probe", result.Stage)
	require.Equal(t, "address_book_probe_ok", result.Summary)
}

func TestDingTalkConnectivityMapsInvalidCredentials(t *testing.T) {
	svc := newDingTalkConnectivityTestService(t, dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "/gettoken", req.URL.Path)
		return dingTalkJSONResponse(`{"errcode":40014,"errmsg":"invalid app secret: plain-secret"}`), nil
	}))

	result, err := svc.Test(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, dtoenterprise.DingTalkConnectivityAuthInvalidCredentials, result.Code)
	require.Equal(t, "access_token", result.Stage)
	require.Equal(t, "token_invalid_credentials", result.Summary)
}

func TestDingTalkConnectivityMapsPermissionInsufficient(t *testing.T) {
	svc := newDingTalkConnectivityTestService(t, dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/gettoken":
			return dingTalkJSONResponse(`{"errcode":0,"access_token":"token-secret"}`), nil
		case "/topapi/v2/department/listsub":
			return dingTalkJSONResponse(`{"errcode":60020,"errmsg":"access denied token-secret"}`), nil
		default:
			return dingTalkStatusResponse(http.StatusNotFound, `{}`), nil
		}
	}))

	result, err := svc.Test(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, dtoenterprise.DingTalkConnectivityPermissionInsufficient, result.Code)
	require.Equal(t, "address_book_probe", result.Stage)
	require.Equal(t, "address_book_permission_denied", result.Summary)
}

func TestDingTalkConnectivityMapsNetworkFailure(t *testing.T) {
	svc := newDingTalkConnectivityTestService(t, dingTalkNetworkFailureRoundTripper())

	result, err := svc.Test(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, dtoenterprise.DingTalkConnectivityNetworkUnreachable, result.Code)
	require.Equal(t, "access_token", result.Stage)
	require.Equal(t, "token_request_failed", result.Summary)
}

func TestDingTalkConnectivityMapsCallbackMisconfigured(t *testing.T) {
	_, db := newDingTalkConfigTestService(t)
	require.NoError(t, db.Create(&entmodel.DingTalkConfig{
		TenantId:    0,
		CorpId:      "corp-id",
		AppKey:      "app-key",
		AppSecret:   "plain-secret",
		CallbackUrl: "ftp://example.com/callback",
	}).Error)

	result, err := entservice.NewDingTalkConnectivityService(db, nil).Test(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, dtoenterprise.DingTalkConnectivityCallbackMisconfigured, result.Code)
	require.Equal(t, "callback", result.Stage)
	require.Equal(t, "callback_url_invalid", result.Summary)
}

func TestDingTalkConnectivityNotificationOnlyUsesApplicationToken(t *testing.T) {
	for _, test := range []struct {
		name         string
		status       int
		response     string
		loginEnabled bool
		wantCode     string
		wantStage    string
	}{
		{name: "notification only", status: http.StatusOK, response: `{"accessToken":"token-secret","expireIn":3600}`, wantCode: dtoenterprise.DingTalkConnectivityAuthSuccess, wantStage: "robot_access_token"},
		{name: "invalid credentials", status: http.StatusUnauthorized, response: `{"code":"InvalidAuthentication","message":"plain-secret rejected"}`, wantCode: dtoenterprise.DingTalkConnectivityAuthInvalidCredentials, wantStage: "robot_access_token"},
		{name: "expired token", status: http.StatusOK, response: `{"accessToken":"token-secret","expireIn":0}`, wantCode: dtoenterprise.DingTalkConnectivityAuthInvalidCredentials, wantStage: "robot_access_token"},
		{name: "login still requires callback", loginEnabled: true, wantCode: dtoenterprise.DingTalkConnectivityCallbackMisconfigured, wantStage: "callback"},
	} {
		t.Run(test.name, func(t *testing.T) {
			type requestCapture struct {
				method, path, query string
				body                []byte
				err                 error
			}
			requests := make(chan requestCapture, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, err := io.ReadAll(req.Body)
				requests <- requestCapture{method: req.Method, path: req.URL.Path, query: req.URL.RawQuery, body: body, err: err}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.response)
			}))
			t.Cleanup(server.Close)
			_, db := newDingTalkConfigTestService(t)
			require.NoError(t, db.Create(&entmodel.DingTalkConfig{
				CorpId: "corp-id", AppKey: "app-key", AppSecret: "plain-secret", RobotCode: "ding-robot",
				NotificationEnabled: true, LoginEnabled: test.loginEnabled,
			}).Error)
			client := entservice.NewDingTalkClient(entservice.WithDingTalkAPIBaseURL(server.URL), entservice.WithDingTalkHTTPClient(server.Client()))
			result, err := entservice.NewDingTalkConnectivityService(db, client).Test(context.Background(), 0)
			require.NoError(t, err)
			assert.Equal(t, test.wantCode, result.Code)
			assert.Equal(t, test.wantStage, result.Stage)
			assert.NotContains(t, result.Summary, "plain-secret")
			assert.NotContains(t, result.Summary, "token-secret")
			if test.loginEnabled {
				assert.Empty(t, requests)
				return
			}
			require.Len(t, requests, 1)
			captured := <-requests
			require.NoError(t, captured.err)
			assert.Equal(t, http.MethodPost, captured.method)
			assert.Equal(t, "/v1.0/oauth2/accessToken", captured.path)
			assert.Empty(t, captured.query)
			var credentials map[string]string
			require.NoError(t, common.Unmarshal(captured.body, &credentials))
			assert.Equal(t, map[string]string{"appKey": "app-key", "appSecret": "plain-secret"}, credentials)
			if test.wantCode == dtoenterprise.DingTalkConnectivityAuthSuccess {
				assert.Equal(t, "application_token_ok", result.Summary)
			}
		})
	}
}

func newDingTalkConnectivityTestService(t *testing.T, transport http.RoundTripper) *entservice.DingTalkConnectivityService {
	t.Helper()

	_, db := newDingTalkConfigTestService(t)
	secret := "plain-secret"
	require.NoError(t, db.Create(&entmodel.DingTalkConfig{
		TenantId:     0,
		CorpId:       "corp-id",
		AppKey:       "app-key",
		AppSecret:    secret,
		CallbackUrl:  "http://127.0.0.1:3001/oauth/dingtalk",
		LoginEnabled: true,
		SyncEnabled:  true,
	}).Error)

	client := entservice.NewDingTalkClient(
		entservice.WithDingTalkOpenAPIBaseURL("https://openapi.example.test"),
		entservice.WithDingTalkHTTPClient(&http.Client{
			Timeout:   time.Second,
			Transport: transport,
		}),
	)
	return entservice.NewDingTalkConnectivityService(db, client)
}
