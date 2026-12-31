package enterprise_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	entservice "github.com/QuantumNous/new-api/service/enterprise"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDingTalkOAuthUsesNewAPIBaseURLAndCamelCaseTokenResponse(t *testing.T) {
	httpClient := dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "https://api.example.test/v1.0/oauth2/userAccessToken", req.URL.String())
		require.Equal(t, "api.example.test", req.Host)
		require.Equal(t, "/v1.0/oauth2/userAccessToken", req.URL.Path)
		require.Equal(t, http.MethodPost, req.Method)
		return dingTalkJSONResponse(`{"accessToken":" user-token ","expireIn":7200,"refreshToken":"refresh-token","refreshExpireIn":604800,"openId":"open-1","unionId":"union-1"}`), nil
	})

	client := entservice.NewDingTalkClient(
		entservice.WithDingTalkOpenAPIBaseURL("https://openapi.example.test"),
		entservice.WithDingTalkAPIBaseURL("https://api.example.test"),
		entservice.WithDingTalkHTTPClient(&http.Client{
			Timeout:   time.Second,
			Transport: httpClient,
		}),
	)

	token, err := client.ExchangeOAuthCode(context.Background(), "app-key", "plain-secret", "code-1")

	require.NoError(t, err)
	require.Equal(t, "user-token", token.AccessToken)
	require.Equal(t, int64(7200), token.ExpiresIn)
	require.Equal(t, "refresh-token", token.RefreshToken)
	require.Equal(t, int64(604800), token.RefreshTokenExpiresIn)
	require.Equal(t, "open-1", token.OpenId)
	require.Equal(t, "union-1", token.UnionId)
}

func TestDingTalkOAuthUserInfoUsesNewAPIBaseURLAndCamelCaseIdentity(t *testing.T) {
	httpClient := dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "https://api.example.test/v1.0/contact/users/me", req.URL.String())
		require.Equal(t, "/v1.0/contact/users/me", req.URL.Path)
		require.Equal(t, "user-token", req.Header.Get("x-acs-dingtalk-access-token"))
		return dingTalkJSONResponse(`{"nick":"Zhang San","openId":"open-1","unionId":"union-1","email":"zhangsan@example.com","mobile":"155****3240"}`), nil
	})

	client := entservice.NewDingTalkClient(
		entservice.WithDingTalkOpenAPIBaseURL("https://openapi.example.test"),
		entservice.WithDingTalkAPIBaseURL("https://api.example.test"),
		entservice.WithDingTalkHTTPClient(&http.Client{
			Timeout:   time.Second,
			Transport: httpClient,
		}),
	)

	user, err := client.GetOAuthUserInfo(context.Background(), "user-token")

	require.NoError(t, err)
	require.Equal(t, "union-1", user.UnionId)
	require.Equal(t, "open-1", user.OpenId)
	require.Equal(t, "Zhang San", user.Nick)
	require.Equal(t, "zhangsan@example.com", user.Email)
	require.Equal(t, "155****3240", user.Mobile)
}

func TestDingTalkUserGetIgnoresNonCanonicalLeaderInDeptShape(t *testing.T) {
	httpClient := dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/topapi/v2/user/get", req.URL.Path)
		require.Equal(t, "app-token", req.URL.Query().Get("access_token"))
		return dingTalkJSONResponse(`{"errcode":0,"result":{"userid":"staff-1","unionid":"union-1","name":"Ding Employee","email":"ding.employee@example.com","mobile":"13800000000","active":true,"dept_id_list":[2],"leader_in_dept":{"dept_id":2,"leader":true}}}`), nil
	})
	client := entservice.NewDingTalkClient(
		entservice.WithDingTalkOpenAPIBaseURL("https://openapi.example.test"),
		entservice.WithDingTalkHTTPClient(&http.Client{Transport: httpClient}),
	)

	user, err := client.GetUserById(context.Background(), "app-token", "staff-1")

	require.NoError(t, err)
	require.NotNil(t, user.Active)
	assert.Equal(t, "staff-1", user.UserId)
	assert.Equal(t, "union-1", user.UnionId)
	assert.Equal(t, []int64{2}, user.DeptIdList)
	assert.True(t, *user.Active)
}

func TestDingTalkDirectoryRetriesOnlyTransientFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		err        error
		wantCalls  int
		wantCode   int
		wantReason string
	}{
		{name: "network", err: errors.New("connection reset with token-secret"), wantCalls: 2},
		{name: "timeout", err: &net.DNSError{Err: "timeout", IsTimeout: true}, wantCalls: 2},
		{name: "request timeout", status: http.StatusRequestTimeout, body: `{}`, wantCalls: 2},
		{name: "rate limited", status: http.StatusTooManyRequests, body: `<html>slow down</html>`, wantCalls: 2},
		{name: "server error", status: http.StatusInternalServerError, body: `{}`, wantCalls: 2},
		{name: "gateway error", status: http.StatusBadGateway, body: `<html>bad gateway</html>`, wantCalls: 2},
		{name: "unavailable", status: http.StatusServiceUnavailable, body: `{}`, wantCalls: 2},
		{name: "gateway timeout", status: http.StatusGatewayTimeout, body: `{}`, wantCalls: 2},
		{name: "truncated response", status: http.StatusOK, body: `{"errcode":0,"result":[`, wantCalls: 2},
		{name: "system busy", status: http.StatusOK, body: `{"errcode":-1}`, wantCalls: 2},
		{name: "global QPS", status: http.StatusOK, body: `{"errcode":90002}`, wantCalls: 2},
		{name: "enterprise QPS", status: http.StatusOK, body: `{"errcode":90018}`, wantCalls: 2},
		{name: "third party QPS", status: http.StatusOK, body: `{"errcode":90019}`, wantCalls: 2},
		{name: "invalid token", status: http.StatusOK, body: `{"errcode":40014,"errmsg":"token-secret"}`, wantCalls: 1, wantCode: 40014, wantReason: "department_list_failed"},
		{name: "permission denied", status: http.StatusOK, body: `{"errcode":50002}`, wantCalls: 1, wantCode: 50002, wantReason: "department_list_failed"},
		{name: "ambiguous authentication error", status: http.StatusOK, body: `{"errcode":88,"sub_code":"60011"}`, wantCalls: 1, wantCode: 88, wantReason: "department_list_failed"},
		{name: "HTTP permission denied", status: http.StatusForbidden, body: `{"errcode":-1}`, wantCalls: 1, wantCode: -1, wantReason: "department_list_http_error"},
		{name: "invalid parameters", status: http.StatusBadRequest, body: `{}`, wantCalls: 1, wantReason: "department_list_http_error"},
		{name: "invalid response", status: http.StatusOK, body: `<html>invalid</html>`, wantCalls: 1, wantReason: "department_list_response_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					require.Equal(t, http.MethodPost, req.Method)
					require.Equal(t, "/topapi/v2/department/listsub", req.URL.Path)
					require.Equal(t, "token-secret", req.URL.Query().Get("access_token"))
					var request struct {
						DepartmentID int64 `json:"dept_id"`
					}
					require.NoError(t, common.DecodeJson(req.Body, &request))
					assert.Equal(t, int64(10), request.DepartmentID)
					if calls > 1 {
						return dingTalkJSONResponse(`{"errcode":0,"result":[{"dept_id":20,"name":"Engineering"}]}`), nil
					}
					if tc.err != nil {
						return nil, tc.err
					}
					return dingTalkStatusResponse(tc.status, tc.body), nil
				})}))

				departments, err := client.ListSubDepartments(t.Context(), "token-secret", 10)

				assert.Equal(t, tc.wantCalls, calls)
				if tc.wantCalls == 2 {
					require.NoError(t, err)
					assert.Equal(t, []entservice.DingTalkDepartmentInfo{{DeptId: 20, Name: "Engineering"}}, departments)
					return
				}
				var apiErr *entservice.DingTalkAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Nil(t, departments)
				assert.Equal(t, tc.wantCode, apiErr.ErrCode)
				assert.Equal(t, tc.status, apiErr.HTTPStatus)
				assert.Equal(t, tc.wantReason, apiErr.Summary)
				assert.Equal(t, 1, apiErr.Attempts)
				assert.NotContains(t, err.Error(), "token-secret")
			})
		})
	}
}

func TestDingTalkDirectoryRetryLimitPreservesDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		err     error
		code    int
		network bool
		timeout bool
	}{
		{name: "provider", status: http.StatusOK, body: `{"errcode":90018,"errmsg":"token-secret"}`, code: 90018},
		{name: "HTTP", status: http.StatusServiceUnavailable, body: `<html>token-secret</html>`},
		{name: "timeout", err: &net.DNSError{Err: "token-secret", IsTimeout: true}, network: true, timeout: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls []time.Time
				client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
					calls = append(calls, time.Now())
					if tc.err != nil {
						return nil, tc.err
					}
					return dingTalkStatusResponse(tc.status, tc.body), nil
				})}))

				departments, err := client.ListSubDepartments(t.Context(), "token-secret", 10)

				var apiErr *entservice.DingTalkAPIError
				require.ErrorAs(t, err, &apiErr)
				require.Len(t, calls, 3)
				assert.Equal(t, time.Second, calls[1].Sub(calls[0]))
				assert.Equal(t, 2*time.Second, calls[2].Sub(calls[1]))
				assert.Nil(t, departments)
				assert.Equal(t, 3, apiErr.Attempts)
				assert.Equal(t, "department_list", apiErr.Stage)
				assert.Equal(t, tc.code, apiErr.ErrCode)
				assert.Equal(t, tc.status, apiErr.HTTPStatus)
				assert.Equal(t, tc.network, apiErr.Network)
				assert.Equal(t, tc.timeout, apiErr.Timeout)
				assert.NotContains(t, err.Error(), "token-secret")
			})
		})
	}
}

func TestDingTalkDirectoryRetriesCurrentUserPage(t *testing.T) {
	for _, recoverPage := range []bool{true, false} {
		t.Run(map[bool]string{true: "recover", false: "exhaust"}[recoverPage], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var cursors []int64
				pageAttempts := 0
				client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					require.Equal(t, "/topapi/v2/user/list", req.URL.Path)
					var request struct {
						DepartmentID int64 `json:"dept_id"`
						Cursor       int64 `json:"cursor"`
						Size         int   `json:"size"`
					}
					require.NoError(t, common.DecodeJson(req.Body, &request))
					assert.Equal(t, int64(10), request.DepartmentID)
					assert.Equal(t, 100, request.Size)
					cursors = append(cursors, request.Cursor)
					if request.Cursor == 0 {
						return dingTalkJSONResponse(`{"errcode":0,"result":{"list":[{"userid":"staff-1"}],"has_more":true,"next_cursor":100}}`), nil
					}
					assert.Equal(t, int64(100), request.Cursor)
					pageAttempts++
					if !recoverPage || pageAttempts == 1 {
						return dingTalkStatusResponse(http.StatusServiceUnavailable, `<html>unavailable</html>`), nil
					}
					return dingTalkJSONResponse(`{"errcode":0,"result":{"list":[{"userid":"staff-2"}],"has_more":false}}`), nil
				})}))

				users, err := client.ListDepartmentUsers(t.Context(), "token-secret", 10)

				if recoverPage {
					require.NoError(t, err)
					assert.Equal(t, []int64{0, 100, 100}, cursors)
					assert.Equal(t, []entservice.DingTalkDepartmentUserInfo{{UserId: "staff-1"}, {UserId: "staff-2"}}, users)
					return
				}
				var apiErr *entservice.DingTalkAPIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, "department_users", apiErr.Stage)
				assert.Equal(t, 3, apiErr.Attempts)
				assert.Equal(t, []int64{0, 100, 100, 100}, cursors)
				assert.Nil(t, users, "an incomplete department must not be returned as a complete directory")
			})
		})
	}
}

func TestDingTalkDirectoryRetryHonorsContext(t *testing.T) {
	for _, cancelBeforeRequest := range []bool{true, false} {
		t.Run(map[bool]string{true: "already canceled", false: "deadline during backoff"}[cancelBeforeRequest], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
				defer cancel()
				wantCalls := 1
				wantErr := context.DeadlineExceeded
				if cancelBeforeRequest {
					cancel()
					wantCalls = 0
					wantErr = context.Canceled
				}
				calls := 0
				client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
					calls++
					return dingTalkStatusResponse(http.StatusTooManyRequests, `{}`), nil
				})}))

				departments, err := client.ListSubDepartments(ctx, "token-secret", 10)

				assert.ErrorIs(t, err, wantErr)
				assert.Nil(t, departments)
				assert.Equal(t, wantCalls, calls)
			})
		})
	}
}

type dingTalkCanceledResponseBody struct {
	cancel context.CancelFunc
	closed bool
}

func (body *dingTalkCanceledResponseBody) Read([]byte) (int, error) {
	body.cancel()
	return 0, context.Canceled
}

func (body *dingTalkCanceledResponseBody) Close() error {
	body.closed = true
	return nil
}

func TestDingTalkDirectoryDoesNotRetryCanceledRequests(t *testing.T) {
	for _, phase := range []string{"request", "response"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			body := &dingTalkCanceledResponseBody{cancel: cancel}
			calls := 0
			client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
				calls++
				if phase == "request" {
					cancel()
					return nil, ctx.Err()
				}
				resp := dingTalkJSONResponse(`{}`)
				resp.Body = body
				return resp, nil
			})}))

			departments, err := client.ListSubDepartments(ctx, "token-secret", 10)

			assert.ErrorIs(t, err, context.Canceled)
			assert.Nil(t, departments)
			assert.Equal(t, 1, calls)
			if phase == "response" {
				assert.True(t, body.closed)
			}
		})
	}
}

func TestDingTalkDirectoryRetryHonorsServerCooldown(t *testing.T) {
	for _, tc := range []struct {
		name       string
		retryAfter string
		wantDelay  time.Duration
		wantCalls  int
	}{
		{name: "seconds", retryAfter: "5", wantDelay: 5 * time.Second, wantCalls: 2},
		{name: "HTTP date", retryAfter: "Sat, 01 Jan 2000 00:00:05 GMT", wantDelay: 5 * time.Second, wantCalls: 2},
		{name: "invalid cooldown", retryAfter: "invalid", wantDelay: time.Second, wantCalls: 2},
		{name: "maximum cooldown", retryAfter: "30", wantDelay: 30 * time.Second, wantCalls: 2},
		{name: "long cooldown", retryAfter: "31", wantCalls: 1},
		{name: "overflow cooldown", retryAfter: "18446744073709551616", wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls []time.Time
				client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
					calls = append(calls, time.Now())
					if len(calls) > 1 {
						return dingTalkJSONResponse(`{"errcode":0,"result":[]}`), nil
					}
					resp := dingTalkStatusResponse(http.StatusTooManyRequests, `{}`)
					resp.Header.Set("Retry-After", tc.retryAfter)
					return resp, nil
				})}))

				_, err := client.ListSubDepartments(t.Context(), "token-secret", 10)

				require.Len(t, calls, tc.wantCalls)
				if tc.wantCalls == 1 {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.wantDelay, calls[1].Sub(calls[0]))
			})
		})
	}
}

func TestDingTalkDirectoryRetryPolicyDoesNotReplayOAuthCodes(t *testing.T) {
	calls := 0
	client := entservice.NewDingTalkClient(entservice.WithDingTalkHTTPClient(&http.Client{Transport: dingTalkRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		calls++
		return dingTalkStatusResponse(http.StatusServiceUnavailable, `{}`), nil
	})}))

	_, err := client.ExchangeOAuthCode(t.Context(), "app-key", "app-secret", "single-use-code")

	require.Error(t, err)
	assert.Equal(t, 1, calls)
}
