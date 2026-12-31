package enterprise

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	defaultDingTalkOpenAPIBaseURL = "https://oapi.dingtalk.com"
	defaultDingTalkAPIBaseURL     = "https://api.dingtalk.com"
	defaultDingTalkAPITimeout     = 10 * time.Second
)

type DingTalkHTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type DingTalkClient struct {
	httpClient     DingTalkHTTPClient
	openAPIBaseURL string
	apiBaseURL     string
}

type DingTalkClientOption func(*DingTalkClient)

type DingTalkAPIError struct {
	Stage      string
	ErrCode    int
	HTTPStatus int
	Summary    string
	Network    bool
	Timeout    bool
	Attempts   int
}

type dingTalkAPIEnvelope struct {
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
	AccessToken string `json:"access_token"`
}

type DingTalkOAuthToken struct {
	AccessToken           string
	RefreshToken          string
	ExpiresIn             int64
	RefreshTokenExpiresIn int64
	TokenType             string
	OpenId                string
	UnionId               string
}

type DingTalkRobotAccessToken struct {
	AccessToken string
	ExpiresIn   int64
}

// GetRobotAccessToken keeps application credentials out of URLs used by the
// notification flow. OAuth login and directory clients retain their own APIs.
func (c *DingTalkClient) GetRobotAccessToken(ctx context.Context, appKey string, appSecret string) (DingTalkRobotAccessToken, error) {
	body, err := common.Marshal(map[string]string{"appKey": appKey, "appSecret": appSecret})
	if err != nil {
		return DingTalkRobotAccessToken{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/v1.0/oauth2/accessToken", bytes.NewReader(body))
	if err != nil {
		return DingTalkRobotAccessToken{}, &DingTalkAPIError{Stage: "robot_access_token", Summary: "DingTalk application token request is invalid."}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.doRobotRequest(req)
	if err != nil {
		return DingTalkRobotAccessToken{}, &DingTalkAPIError{Stage: "robot_access_token", Summary: "DingTalk application token request failed.", Network: true}
	}
	defer resp.Body.Close()
	var payload struct {
		AccessToken string `json:"accessToken"`
		ExpireIn    int64  `json:"expireIn"`
		Code        string `json:"code"`
		ErrCode     int    `json:"errcode"`
	}
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return DingTalkRobotAccessToken{}, &DingTalkAPIError{Stage: "robot_access_token", HTTPStatus: resp.StatusCode, Summary: "DingTalk application token response is invalid."}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || payload.Code != "" || payload.ErrCode != 0 || strings.TrimSpace(payload.AccessToken) == "" || payload.ExpireIn <= 0 {
		return DingTalkRobotAccessToken{}, &DingTalkAPIError{Stage: "robot_access_token", HTTPStatus: resp.StatusCode, Summary: "DingTalk application token request was rejected."}
	}
	return DingTalkRobotAccessToken{AccessToken: strings.TrimSpace(payload.AccessToken), ExpiresIn: payload.ExpireIn}, nil
}

// SendRobotDirectMessage addresses exactly one staff ID in the application's
// enterprise. A 2xx response alone does not prove that DingTalk accepted it.
func (c *DingTalkClient) SendRobotDirectMessage(ctx context.Context, accessToken string, robotCode string, userId string, content string) (string, error) {
	if strings.TrimSpace(accessToken) == "" || strings.TrimSpace(robotCode) == "" || strings.TrimSpace(userId) == "" {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", Summary: "DingTalk robot message parameters are invalid."}
	}
	msgParam, err := common.Marshal(map[string]string{"content": content})
	if err != nil {
		return "", err
	}
	body, err := common.Marshal(map[string]any{
		"robotCode": robotCode,
		"userIds":   []string{userId},
		"msgKey":    "sampleText",
		"msgParam":  string(msgParam),
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/v1.0/robot/oToMessages/batchSend", bytes.NewReader(body))
	if err != nil {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", Summary: "DingTalk robot message request is invalid."}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-acs-dingtalk-access-token", accessToken)
	resp, err := c.doRobotRequest(req)
	if err != nil {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", Summary: "DingTalk robot message request failed.", Network: true}
	}
	defer resp.Body.Close()
	var payload struct {
		ProcessQueryKey           string   `json:"processQueryKey"`
		FilteredStaffIdList       []string `json:"filteredStaffIdList"`
		FlowControlledStaffIdList []string `json:"flowControlledStaffIdList"`
		InvalidStaffIdList        []string `json:"invalidStaffIdList"`
		Code                      string   `json:"code"`
		ErrCode                   int      `json:"errcode"`
	}
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot message response is invalid."}
	}
	if resp.StatusCode == http.StatusForbidden {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot message permission was denied."}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || payload.Code != "" || payload.ErrCode != 0 {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot message request was rejected."}
	}
	if len(payload.InvalidStaffIdList) > 0 {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot recipient is invalid."}
	}
	if len(payload.FilteredStaffIdList) > 0 {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot recipient was filtered."}
	}
	if len(payload.FlowControlledStaffIdList) > 0 {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot message rate limit was reached."}
	}
	if strings.TrimSpace(payload.ProcessQueryKey) == "" {
		return "", &DingTalkAPIError{Stage: "robot_direct_message", HTTPStatus: resp.StatusCode, Summary: "DingTalk robot response did not confirm acceptance."}
	}
	return payload.ProcessQueryKey, nil
}

func (c *DingTalkClient) doRobotRequest(req *http.Request) (*http.Response, error) {
	if client, ok := c.httpClient.(*http.Client); ok {
		// Never forward a token header or replay an application secret body to
		// a redirect target. Clone so OAuth clients retain their existing policy.
		notificationClient := *client
		notificationClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
		return notificationClient.Do(req)
	}
	return c.httpClient.Do(req)
}

type DingTalkOAuthUserInfo struct {
	UnionId string
	OpenId  string
	Nick    string
	Email   string
	Mobile  string
}

type DingTalkContactUserInfo struct {
	UserId  string `json:"userid"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Mobile  string `json:"mobile"`
	Active  *bool  `json:"active"`
	UnionId string `json:"unionid"`
}

type DingTalkDepartmentInfo struct {
	DeptId          int64  `json:"dept_id"`
	Name            string `json:"name"`
	ParentId        int64  `json:"parent_id"`
	AutoAddUser     bool   `json:"auto_add_user"`
	CreateDeptGroup bool   `json:"create_dept_group"`
}

type DingTalkDepartmentUserInfo struct {
	UserId       string  `json:"userid"`
	UnionId      string  `json:"unionid"`
	Name         string  `json:"name"`
	Email        string  `json:"email"`
	Mobile       string  `json:"mobile"`
	Active       *bool   `json:"active"`
	DeptIdList   []int64 `json:"dept_id_list"`
	LeaderInDept *bool   `json:"leader_in_dept"`
}

type dingTalkOAuthTokenRequest struct {
	ClientId     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Code         string `json:"code"`
	GrantType    string `json:"grantType"`
}

type dingTalkOAuthTokenResponse struct {
	AccessToken                 string `json:"accessToken"`
	AccessTokenLegacy           string `json:"access_token"`
	RefreshToken                string `json:"refreshToken"`
	RefreshTokenLegacy          string `json:"refresh_token"`
	ExpiresIn                   int64  `json:"expireIn"`
	ExpiresInLegacy             int64  `json:"expires_in"`
	RefreshTokenExpiresIn       int64  `json:"refreshExpireIn"`
	RefreshTokenExpiresInLegacy int64  `json:"refresh_expires_in"`
	TokenType                   string `json:"tokenType"`
	TokenTypeLegacy             string `json:"token_type"`
	OpenId                      string `json:"openId"`
	OpenIdLegacy                string `json:"open_id"`
	UnionId                     string `json:"unionId"`
	UnionIdLegacy               string `json:"union_id"`
}

type dingTalkOAuthUserInfoResponse struct {
	UnionId       string `json:"unionId"`
	UnionIdLegacy string `json:"union_id"`
	OpenId        string `json:"openId"`
	OpenIdLegacy  string `json:"open_id"`
	Nick          string `json:"nick"`
	Email         string `json:"email"`
	Mobile        string `json:"mobile"`
}

type dingTalkContactUserRequest struct {
	UnionId string `json:"unionid"`
}

type dingTalkContactUserResponse struct {
	ErrCode int                     `json:"errcode"`
	ErrMsg  string                  `json:"errmsg"`
	Result  DingTalkContactUserInfo `json:"result"`
}

type dingTalkDepartmentUserPage struct {
	List       []DingTalkDepartmentUserInfo `json:"list"`
	HasMore    bool                         `json:"has_more"`
	NextCursor int64                        `json:"next_cursor"`
}

type dingTalkUserGetResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
	Result  struct {
		UserId     string  `json:"userid"`
		UnionId    string  `json:"unionid"`
		Name       string  `json:"name"`
		Email      string  `json:"email"`
		Mobile     string  `json:"mobile"`
		Active     *bool   `json:"active"`
		DeptIdList []int64 `json:"dept_id_list"`
	} `json:"result"`
}

func (e *DingTalkAPIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Summary != "" {
		return e.Summary
	}
	if e.Network {
		return "dingtalk network error"
	}
	return fmt.Sprintf("dingtalk api error at %s", e.Stage)
}

func NewDingTalkClient(options ...DingTalkClientOption) *DingTalkClient {
	client := &DingTalkClient{
		httpClient: &http.Client{
			Timeout: defaultDingTalkAPITimeout,
		},
		openAPIBaseURL: defaultDingTalkOpenAPIBaseURL,
		apiBaseURL:     defaultDingTalkAPIBaseURL,
	}
	for _, option := range options {
		option(client)
	}
	return client
}

func WithDingTalkHTTPClient(httpClient DingTalkHTTPClient) DingTalkClientOption {
	return func(client *DingTalkClient) {
		if httpClient != nil {
			client.httpClient = httpClient
		}
	}
}

func WithDingTalkOpenAPIBaseURL(baseURL string) DingTalkClientOption {
	return func(client *DingTalkClient) {
		if strings.TrimSpace(baseURL) != "" {
			client.openAPIBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		}
	}
}

func WithDingTalkAPIBaseURL(baseURL string) DingTalkClientOption {
	return func(client *DingTalkClient) {
		if strings.TrimSpace(baseURL) != "" {
			client.apiBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		}
	}
}

func (c *DingTalkClient) GetAccessToken(ctx context.Context, appKey string, appSecret string) (string, error) {
	tokenURL, err := url.Parse(c.openAPIBaseURL + "/gettoken")
	if err != nil {
		return "", err
	}
	q := tokenURL.Query()
	q.Set("appkey", appKey)
	q.Set("appsecret", appSecret)
	tokenURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", &DingTalkAPIError{Stage: "access_token", Summary: "token_request_failed", Network: true}
	}
	defer resp.Body.Close()

	var payload dingTalkAPIEnvelope
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return "", &DingTalkAPIError{Stage: "access_token", HTTPStatus: resp.StatusCode, Summary: "token_response_invalid"}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", &DingTalkAPIError{Stage: "access_token", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "token_http_error"}
	}
	if payload.ErrCode != 0 || strings.TrimSpace(payload.AccessToken) == "" {
		return "", &DingTalkAPIError{Stage: "access_token", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "token_invalid_credentials"}
	}
	return strings.TrimSpace(payload.AccessToken), nil
}

func (c *DingTalkClient) ExchangeOAuthCode(ctx context.Context, appKey string, appSecret string, code string) (DingTalkOAuthToken, error) {
	tokenURL, err := url.Parse(c.apiBaseURL + "/v1.0/oauth2/userAccessToken")
	if err != nil {
		return DingTalkOAuthToken{}, err
	}
	requestPayload := dingTalkOAuthTokenRequest{
		ClientId:     appKey,
		ClientSecret: appSecret,
		Code:         code,
		GrantType:    "authorization_code",
	}
	body, err := common.Marshal(requestPayload)
	if err != nil {
		return DingTalkOAuthToken{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL.String(), bytes.NewReader(body))
	if err != nil {
		return DingTalkOAuthToken{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DingTalkOAuthToken{}, &DingTalkAPIError{Stage: "oauth_token", Summary: "oauth_token_request_failed", Network: true}
	}
	defer resp.Body.Close()

	var payload dingTalkOAuthTokenResponse
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return DingTalkOAuthToken{}, &DingTalkAPIError{Stage: "oauth_token", HTTPStatus: resp.StatusCode, Summary: "oauth_token_response_invalid"}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return DingTalkOAuthToken{}, &DingTalkAPIError{Stage: "oauth_token", HTTPStatus: resp.StatusCode, Summary: "oauth_token_http_error"}
	}
	token := DingTalkOAuthToken{
		AccessToken:           firstNonEmpty(payload.AccessToken, payload.AccessTokenLegacy),
		RefreshToken:          firstNonEmpty(payload.RefreshToken, payload.RefreshTokenLegacy),
		ExpiresIn:             payload.ExpiresIn,
		RefreshTokenExpiresIn: payload.RefreshTokenExpiresIn,
		TokenType:             firstNonEmpty(payload.TokenType, payload.TokenTypeLegacy),
		OpenId:                firstNonEmpty(payload.OpenId, payload.OpenIdLegacy),
		UnionId:               firstNonEmpty(payload.UnionId, payload.UnionIdLegacy),
	}
	if token.ExpiresIn == 0 {
		token.ExpiresIn = payload.ExpiresInLegacy
	}
	if token.RefreshTokenExpiresIn == 0 {
		token.RefreshTokenExpiresIn = payload.RefreshTokenExpiresInLegacy
	}
	if token.AccessToken == "" {
		return DingTalkOAuthToken{}, &DingTalkAPIError{Stage: "oauth_token", HTTPStatus: resp.StatusCode, Summary: "oauth_token_empty"}
	}
	return token, nil
}

func (c *DingTalkClient) GetOAuthUserInfo(ctx context.Context, userAccessToken string) (DingTalkOAuthUserInfo, error) {
	userURL, err := url.Parse(c.apiBaseURL + "/v1.0/contact/users/me")
	if err != nil {
		return DingTalkOAuthUserInfo{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userURL.String(), nil)
	if err != nil {
		return DingTalkOAuthUserInfo{}, err
	}
	req.Header.Set("x-acs-dingtalk-access-token", strings.TrimSpace(userAccessToken))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DingTalkOAuthUserInfo{}, &DingTalkAPIError{Stage: "oauth_userinfo", Summary: "oauth_userinfo_request_failed", Network: true}
	}
	defer resp.Body.Close()

	var payload dingTalkOAuthUserInfoResponse
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return DingTalkOAuthUserInfo{}, &DingTalkAPIError{Stage: "oauth_userinfo", HTTPStatus: resp.StatusCode, Summary: "oauth_userinfo_response_invalid"}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return DingTalkOAuthUserInfo{}, &DingTalkAPIError{Stage: "oauth_userinfo", HTTPStatus: resp.StatusCode, Summary: "oauth_userinfo_http_error"}
	}
	user := DingTalkOAuthUserInfo{
		UnionId: firstNonEmpty(payload.UnionId, payload.UnionIdLegacy),
		OpenId:  firstNonEmpty(payload.OpenId, payload.OpenIdLegacy),
		Nick:    strings.TrimSpace(payload.Nick),
		Email:   strings.TrimSpace(payload.Email),
		Mobile:  strings.TrimSpace(payload.Mobile),
	}
	if user.UnionId == "" && user.OpenId == "" {
		return DingTalkOAuthUserInfo{}, &DingTalkAPIError{Stage: "oauth_userinfo", HTTPStatus: resp.StatusCode, Summary: "oauth_userinfo_missing_identity"}
	}
	return user, nil
}

func (c *DingTalkClient) GetContactUserByUnionId(ctx context.Context, appAccessToken string, unionId string) (DingTalkContactUserInfo, error) {
	userURL, err := url.Parse(c.openAPIBaseURL + "/topapi/user/getbyunionid")
	if err != nil {
		return DingTalkContactUserInfo{}, err
	}
	q := userURL.Query()
	q.Set("access_token", strings.TrimSpace(appAccessToken))
	userURL.RawQuery = q.Encode()

	body, err := common.Marshal(dingTalkContactUserRequest{UnionId: strings.TrimSpace(unionId)})
	if err != nil {
		return DingTalkContactUserInfo{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, userURL.String(), bytes.NewReader(body))
	if err != nil {
		return DingTalkContactUserInfo{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DingTalkContactUserInfo{}, &DingTalkAPIError{Stage: "contact_user", Summary: "contact_user_request_failed", Network: true}
	}
	defer resp.Body.Close()

	var payload dingTalkContactUserResponse
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return DingTalkContactUserInfo{}, &DingTalkAPIError{Stage: "contact_user", HTTPStatus: resp.StatusCode, Summary: "contact_user_response_invalid"}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return DingTalkContactUserInfo{}, &DingTalkAPIError{Stage: "contact_user", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "contact_user_http_error"}
	}
	if payload.ErrCode != 0 {
		return DingTalkContactUserInfo{}, &DingTalkAPIError{Stage: "contact_user", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "contact_user_lookup_failed"}
	}
	payload.Result.UserId = strings.TrimSpace(payload.Result.UserId)
	payload.Result.Email = strings.TrimSpace(payload.Result.Email)
	payload.Result.Mobile = strings.TrimSpace(payload.Result.Mobile)
	return payload.Result, nil
}

func (c *DingTalkClient) ListSubDepartments(ctx context.Context, accessToken string, departmentId int64) ([]DingTalkDepartmentInfo, error) {
	return readDingTalkDirectory[[]DingTalkDepartmentInfo](ctx, c, "department_list", "/topapi/v2/department/listsub", accessToken, map[string]any{"dept_id": departmentId})
}

func (c *DingTalkClient) ListDepartmentUsers(ctx context.Context, accessToken string, departmentId int64) ([]DingTalkDepartmentUserInfo, error) {
	users := []DingTalkDepartmentUserInfo{}
	cursor := int64(0)
	for {
		page, hasMore, nextCursor, err := c.listDepartmentUserPage(ctx, accessToken, departmentId, cursor)
		if err != nil {
			return nil, err
		}
		users = append(users, page...)
		if !hasMore {
			return users, nil
		}
		cursor = nextCursor
	}
}

func (c *DingTalkClient) listDepartmentUserPage(ctx context.Context, accessToken string, departmentId int64, cursor int64) ([]DingTalkDepartmentUserInfo, bool, int64, error) {
	page, err := readDingTalkDirectory[dingTalkDepartmentUserPage](ctx, c, "department_users", "/topapi/v2/user/list", accessToken, map[string]any{
		"dept_id": departmentId,
		"cursor":  cursor,
		"size":    100,
	})
	if err != nil {
		return nil, false, 0, err
	}
	return normalizeDingTalkDepartmentUsers(page.List), page.HasMore, page.NextCursor, nil
}

// Only directory reads are replayed. OAuth code exchanges and message delivery
// must not inherit retries from this policy.
func readDingTalkDirectory[T any](ctx context.Context, client *DingTalkClient, stage string, path string, accessToken string, request any) (T, error) {
	var zero T
	requestURL, err := url.Parse(client.openAPIBaseURL + path)
	if err != nil {
		return zero, err
	}
	query := requestURL.Query()
	query.Set("access_token", strings.TrimSpace(accessToken))
	requestURL.RawQuery = query.Encode()
	body, err := common.Marshal(request)
	if err != nil {
		return zero, err
	}

	var apiErr *DingTalkAPIError
	var retryDelay time.Duration
	for attempt := range 3 {
		if retryDelay > 0 {
			timer := time.NewTimer(retryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return zero, ctx.Err()
			case <-timer.C:
			}
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL.String(), bytes.NewReader(body))
		if err != nil {
			return zero, err
		}
		req.Header.Set("Content-Type", "application/json")
		apiErr = &DingTalkAPIError{Stage: stage, Attempts: attempt + 1}
		retryable := false
		retryAfter := ""
		resp, err := client.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return zero, ctx.Err()
			}
			var networkErr net.Error
			apiErr.Summary = stage + "_request_failed"
			apiErr.Network = true
			apiErr.Timeout = errors.As(err, &networkErr) && networkErr.Timeout()
			retryable = true
		} else {
			var payload struct {
				ErrCode int `json:"errcode"`
				Result  T   `json:"result"`
			}
			decodeErr := common.DecodeJson(resp.Body, &payload)
			resp.Body.Close()
			if ctx.Err() != nil {
				return zero, ctx.Err()
			}
			apiErr.HTTPStatus = resp.StatusCode
			apiErr.ErrCode = payload.ErrCode
			retryAfter = resp.Header.Get("Retry-After")
			switch {
			case resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices:
				apiErr.Summary = stage + "_http_error"
				switch resp.StatusCode {
				case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
					retryable = true
				}
			case decodeErr != nil:
				var networkErr net.Error
				apiErr.Summary = stage + "_response_invalid"
				apiErr.Timeout = errors.As(decodeErr, &networkErr) && networkErr.Timeout()
				apiErr.Network = networkErr != nil || errors.Is(decodeErr, io.EOF) || errors.Is(decodeErr, io.ErrUnexpectedEOF)
				retryable = apiErr.Network
			case payload.ErrCode != 0:
				apiErr.Summary = stage + "_failed"
				// DingTalk's system-busy and short-term QPS limits. Do not
				// retry invalid tokens, permissions, or ambiguous error 88.
				switch payload.ErrCode {
				case -1, 90002, 90018, 90019:
					retryable = true
				}
			default:
				return payload.Result, nil
			}
		}
		if !retryable || attempt == 2 {
			return zero, apiErr
		}
		retryDelay = time.Second << attempt
		// Honor a server cooldown without allowing one directory request to
		// consume the whole sync deadline. Longer cooldowns remain failures.
		seconds, secondsErr := strconv.ParseUint(retryAfter, 10, 64)
		if seconds > 30 {
			return zero, apiErr
		}
		if secondsErr == nil {
			retryDelay = max(retryDelay, time.Duration(seconds)*time.Second)
		} else if retryAt, err := http.ParseTime(retryAfter); err == nil {
			delay := time.Until(retryAt)
			if delay > 30*time.Second {
				return zero, apiErr
			}
			retryDelay = max(retryDelay, delay)
		}
		common.SysLog(common.LogText("DingTalk directory request retry: stage=%s attempt=%d http_status=%d err_code=%d network=%t timeout=%t delay=%s", stage, apiErr.Attempts, apiErr.HTTPStatus, apiErr.ErrCode, apiErr.Network, apiErr.Timeout, retryDelay))
	}
	return zero, apiErr
}

func (c *DingTalkClient) GetUserById(ctx context.Context, accessToken string, userId string) (DingTalkDepartmentUserInfo, error) {
	userURL, err := url.Parse(c.openAPIBaseURL + "/topapi/v2/user/get")
	if err != nil {
		return DingTalkDepartmentUserInfo{}, err
	}
	q := userURL.Query()
	q.Set("access_token", strings.TrimSpace(accessToken))
	userURL.RawQuery = q.Encode()

	body, err := common.Marshal(map[string]any{"userid": strings.TrimSpace(userId)})
	if err != nil {
		return DingTalkDepartmentUserInfo{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, userURL.String(), bytes.NewReader(body))
	if err != nil {
		return DingTalkDepartmentUserInfo{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DingTalkDepartmentUserInfo{}, &DingTalkAPIError{Stage: "user_get", Summary: "user_get_request_failed", Network: true}
	}
	defer resp.Body.Close()

	var payload dingTalkUserGetResponse
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return DingTalkDepartmentUserInfo{}, &DingTalkAPIError{Stage: "user_get", HTTPStatus: resp.StatusCode, Summary: "user_get_response_invalid"}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return DingTalkDepartmentUserInfo{}, &DingTalkAPIError{Stage: "user_get", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "user_get_http_error"}
	}
	if payload.ErrCode != 0 {
		return DingTalkDepartmentUserInfo{}, &DingTalkAPIError{Stage: "user_get", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "user_get_failed"}
	}
	user := DingTalkDepartmentUserInfo{
		UserId:     payload.Result.UserId,
		UnionId:    payload.Result.UnionId,
		Name:       payload.Result.Name,
		Email:      payload.Result.Email,
		Mobile:     payload.Result.Mobile,
		Active:     payload.Result.Active,
		DeptIdList: payload.Result.DeptIdList,
	}
	user.UserId = strings.TrimSpace(user.UserId)
	user.UnionId = strings.TrimSpace(user.UnionId)
	user.Email = strings.TrimSpace(user.Email)
	user.Mobile = strings.TrimSpace(user.Mobile)
	return user, nil
}

func (c *DingTalkClient) ProbeAddressBookPermission(ctx context.Context, accessToken string) error {
	probeURL, err := url.Parse(c.openAPIBaseURL + "/topapi/v2/department/listsub")
	if err != nil {
		return err
	}
	q := probeURL.Query()
	q.Set("access_token", accessToken)
	probeURL.RawQuery = q.Encode()

	body, err := common.Marshal(map[string]any{"dept_id": 1})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, probeURL.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return &DingTalkAPIError{Stage: "address_book_probe", Summary: "address_book_probe_failed", Network: true}
	}
	defer resp.Body.Close()

	var payload dingTalkAPIEnvelope
	if err := common.DecodeJson(resp.Body, &payload); err != nil {
		return &DingTalkAPIError{Stage: "address_book_probe", HTTPStatus: resp.StatusCode, Summary: "address_book_response_invalid"}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &DingTalkAPIError{Stage: "address_book_probe", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "address_book_http_error"}
	}
	if payload.ErrCode != 0 {
		return &DingTalkAPIError{Stage: "address_book_probe", ErrCode: payload.ErrCode, HTTPStatus: resp.StatusCode, Summary: "address_book_permission_denied"}
	}
	return nil
}

func normalizeDingTalkDepartmentUsers(users []DingTalkDepartmentUserInfo) []DingTalkDepartmentUserInfo {
	normalized := make([]DingTalkDepartmentUserInfo, 0, len(users))
	for _, user := range users {
		user.UserId = strings.TrimSpace(user.UserId)
		user.UnionId = strings.TrimSpace(user.UnionId)
		user.Email = strings.TrimSpace(user.Email)
		user.Mobile = strings.TrimSpace(user.Mobile)
		if user.UserId == "" {
			continue
		}
		normalized = append(normalized, user)
	}
	return normalized
}

func dingTalkAPIError(err error) (*DingTalkAPIError, bool) {
	var apiErr *DingTalkAPIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}
