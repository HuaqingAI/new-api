package enterprise

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

const hoseResponseLimit = 8 << 20

var (
	hoseDecimalPattern    = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,17})(?:\.[0-9]{1,2})?$`)
	hoseRatePattern       = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,11})(?:\.[0-9]{1,12})?$`)
	hoseOuterPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
	hoseIDPattern         = regexp.MustCompile(`^[A-Za-z0-9_:$@.-]{1,256}$`)
	hoseEnvironmentClient struct {
		sync.Mutex
		client *HoseClient
	}
)

type HoseClient struct {
	httpClient *http.Client
	appKey     string
	appSecret  string
	tokenMu    sync.Mutex
	token      string
	tokenUntil time.Time
}

type HoseClientOption func(*HoseClient)

// WithHoseTransport permits controlled transport injection, including local
// test fixtures. The production destination and redirect policy remain fixed.
func WithHoseTransport(transport http.RoundTripper) HoseClientOption {
	return func(client *HoseClient) {
		if transport != nil {
			client.httpClient.Transport = transport
		}
	}
}

func NewHoseClientFromEnv() (*HoseClient, error) {
	hoseEnvironmentClient.Lock()
	defer hoseEnvironmentClient.Unlock()
	appKey := strings.TrimSpace(os.Getenv("HOSE_APP_KEY"))
	appSecret := strings.TrimSpace(os.Getenv("HOSE_APP_SECRET"))
	if appKey == "" || appSecret == "" {
		hoseEnvironmentClient.client = nil
		return nil, &HoseError{Code: "HOSE_NOT_CONFIGURED", cause: ErrHoseNotConfigured}
	}
	if client := hoseEnvironmentClient.client; client != nil && client.appKey == appKey && client.appSecret == appSecret {
		return client, nil
	}
	// Only the application credential/token is shared. Employee sessions and
	// identity checks remain request-scoped and are never cached here.
	client, err := NewHoseClient(appKey, appSecret)
	hoseEnvironmentClient.client = client
	return client, err
}

func NewHoseClient(appKey, appSecret string, options ...HoseClientOption) (*HoseClient, error) {
	if strings.TrimSpace(appKey) == "" || strings.TrimSpace(appSecret) == "" {
		return nil, &HoseError{Code: "HOSE_NOT_CONFIGURED", cause: ErrHoseNotConfigured}
	}
	client := &HoseClient{
		appKey: strings.TrimSpace(appKey), appSecret: strings.TrimSpace(appSecret),
		httpClient: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	for _, option := range options {
		option(client)
	}
	return client, nil
}

type hoseEnvelope struct {
	Raw          common.RawMessage   `json:"-"`
	Value        common.RawMessage   `json:"value"`
	Flow         common.RawMessage   `json:"flow"`
	Items        []common.RawMessage `json:"items"`
	Count        *int                `json:"count"`
	Code         common.RawMessage   `json:"code"`
	ErrorCode    common.RawMessage   `json:"errorCode"`
	Success      *bool               `json:"success"`
	Error        *bool               `json:"error"`
	Type         string              `json:"errorType"`
	ErrorMessage string              `json:"errorMessage"`
}

func (c *HoseClient) request(ctx context.Context, method, path string, query url.Values, token string, session bool, body any) (hoseEnvelope, error) {
	var result hoseEnvelope
	var reader io.Reader
	if body != nil {
		encoded, err := common.Marshal(body)
		if err != nil {
			return result, &HoseError{Code: "HOSE_INVALID_REQUEST", cause: ErrHoseRejected}
		}
		reader = bytes.NewReader(encoded)
	}
	if query == nil {
		query = make(url.Values)
	}
	if token != "" && !session {
		query.Set("accessToken", token)
	}
	endpoint := HoseBaseURL + path
	if len(query) != 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return result, &HoseError{Code: "HOSE_INVALID_REQUEST", cause: ErrHoseRejected}
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		// Do not let net/http transparently replay a business request.
		req.GetBody = nil
	}
	if session {
		req.Header.Set("accesstoken", token)
		req.Header.Set("corpid", HoseCorporationID)
	}
	response, err := c.httpClient.Do(req)
	if err != nil {
		return result, &HoseError{Code: "HOSE_UNAVAILABLE", cause: ErrHoseUnavailable}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, hoseResponseLimit+1))
	validJSON := err == nil && len(data) <= hoseResponseLimit && common.Unmarshal(data, &result) == nil
	if response.StatusCode == http.StatusUnauthorized || validJSON && (common.JsonRawMessageToString(result.Code) == "401" || common.JsonRawMessageToString(result.ErrorCode) == "401") {
		if token != "" && !session {
			c.tokenMu.Lock()
			// A delayed rejection must not evict a different, newer token.
			if c.token == token {
				c.token, c.tokenUntil = "", time.Time{}
			}
			c.tokenMu.Unlock()
		}
		return result, &HoseError{Code: "HOSE_ACCESS_DENIED", cause: ErrHoseRejected}
	}
	if !validJSON {
		return result, &HoseError{Code: "HOSE_INVALID_RESPONSE", cause: ErrHoseInvalidResponse}
	}
	result.Raw = data
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		return result, &HoseError{Code: "HOSE_REDIRECT_REFUSED", cause: ErrHoseUnavailable}
	}
	if response.StatusCode == http.StatusForbidden || strings.Contains(result.Type, "Unauthorized") {
		return result, &HoseError{Code: "HOSE_ACCESS_DENIED", cause: ErrHoseRejected}
	}
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusPreconditionFailed &&
		(strings.Contains(result.ErrorMessage, "单据不存在") || strings.Contains(result.ErrorMessage, "单据已删除")) {
		return result, &HoseError{Code: "HOSE_NOT_FOUND", cause: ErrHoseNotFound}
	}
	if response.StatusCode >= 500 || response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests {
		return result, &HoseError{Code: "HOSE_UNAVAILABLE", cause: ErrHoseUnavailable}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || result.Success != nil && !*result.Success || result.Error != nil && *result.Error {
		return result, &HoseError{Code: "HOSE_REJECTED", cause: ErrHoseRejected}
	}
	for _, code := range []common.RawMessage{result.Code, result.ErrorCode} {
		value := common.JsonRawMessageToString(code)
		if value != "" && value != "null" && value != "0" && value != "200" && value != "SUCCESS" && value != "success" {
			return result, &HoseError{Code: "HOSE_REJECTED", cause: ErrHoseRejected}
		}
	}
	return result, nil
}

func (c *HoseClient) accessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != "" && time.Now().Before(c.tokenUntil.Add(-time.Minute)) {
		return c.token, nil
	}
	response, err := c.request(ctx, http.MethodPost, "/api/openapi/v1/auth/getAccessToken", nil, "", false, map[string]string{
		"appKey": c.appKey, "appSecurity": c.appSecret,
	})
	if err != nil {
		return "", err
	}
	var value struct {
		AccessToken   string `json:"accessToken"`
		CorporationID string `json:"corporationId"`
		ExpireTime    int64  `json:"expireTime"`
	}
	if common.Unmarshal(response.Value, &value) != nil || value.CorporationID != HoseCorporationID || value.AccessToken == "" || value.ExpireTime <= time.Now().Add(time.Minute).UnixMilli() {
		return "", &HoseError{Code: "HOSE_AUTH_SCOPE_INVALID", cause: ErrHoseInvalidIdentity}
	}
	decoded, err := url.PathUnescape(value.AccessToken)
	if err != nil || strings.TrimSpace(decoded) == "" {
		return "", &HoseError{Code: "HOSE_INVALID_RESPONSE", cause: ErrHoseInvalidResponse}
	}
	c.token, c.tokenUntil = decoded, time.UnixMilli(value.ExpireTime)
	return c.token, nil
}

func (c *HoseClient) ResolveStaff(ctx context.Context, userID, dingTalkCorpID string) (HoseStaff, error) {
	if strings.TrimSpace(userID) == "" || len(userID) > 256 || !strings.HasPrefix(dingTalkCorpID, "ding") || !hoseIDPattern.MatchString(dingTalkCorpID) {
		return HoseStaff{}, &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return HoseStaff{}, err
	}
	response, err := c.request(ctx, http.MethodPost, "/api/openapi/v1/staffs/getStaffIds", nil, token, false, map[string]any{
		"type": "USERID", "conditionIds": []string{userID},
	})
	if err != nil {
		return HoseStaff{}, err
	}
	if len(response.Items) != 1 {
		return HoseStaff{}, &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	var item struct {
		ID                string   `json:"id"`
		UserID            string   `json:"userId"`
		Name              string   `json:"name"`
		DefaultDepartment string   `json:"defaultDepartment"`
		Departments       []string `json:"departments"`
		Active            bool     `json:"active"`
		AuthState         *bool    `json:"authState"`
	}
	if common.Unmarshal(response.Items[0], &item) != nil || item.UserID != userID || !item.Active || item.AuthState != nil && !*item.AuthState ||
		!strings.HasPrefix(item.ID, HoseCorporationID+":") || item.ID == HoseCorporationID+":" || item.DefaultDepartment == "" || !slices.Contains(item.Departments, item.DefaultDepartment) {
		return HoseStaff{}, &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	staff := HoseStaff{ID: item.ID, UserID: item.UserID, DingTalkCorpID: dingTalkCorpID, Name: item.Name, DefaultDepartment: item.DefaultDepartment, Departments: item.Departments, Active: item.Active}
	if _, err := c.employeeSession(ctx, staff); err != nil {
		return HoseStaff{}, err
	}
	return staff, nil
}

func validateHoseStaff(staff HoseStaff) error {
	if !staff.Active || staff.UserID == "" || !strings.HasPrefix(staff.DingTalkCorpID, "ding") || !hoseIDPattern.MatchString(staff.DingTalkCorpID) || !strings.HasPrefix(staff.ID, HoseCorporationID+":") || staff.ID == HoseCorporationID+":" ||
		staff.DefaultDepartment == "" || !slices.Contains(staff.Departments, staff.DefaultDepartment) {
		return &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	return nil
}

type hoseTemplate struct {
	ID     string
	Fields map[string]hoseTemplateField
}

type hoseTemplateVisibility struct {
	FullVisible *bool `json:"fullVisible"`
}

type hoseTemplateField struct {
	Type      string            `json:"type"`
	ValueFrom string            `json:"valueFrom"`
	Optional  *bool             `json:"optional"`
	MaxLength int               `json:"maxLength"`
	Min       common.RawMessage `json:"min"`
	Max       common.RawMessage `json:"max"`
}

func (c *HoseClient) template(ctx context.Context, staff HoseStaff) (hoseTemplate, error) {
	var result hoseTemplate
	if err := validateHoseStaff(staff); err != nil {
		return result, err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return result, err
	}
	response, err := c.request(ctx, http.MethodGet, "/api/openapi/v1/specifications/latestByType", url.Values{"type": {"requisition"}}, token, false, nil)
	if err != nil {
		return result, err
	}
	matches := 0
	for _, raw := range response.Items {
		var item struct {
			ID         string                  `json:"id"`
			Active     bool                    `json:"active"`
			Visibility *hoseTemplateVisibility `json:"visibility"`
		}
		if common.Unmarshal(raw, &item) != nil {
			return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
		}
		if item.ID == HoseSpecificationOriginalID && item.Active {
			// This integration supports the company-wide quota template only.
			// Application-token access is not evidence of employee visibility.
			if item.Visibility == nil || item.Visibility.FullVisible == nil || !*item.Visibility.FullVisible {
				return result, &HoseError{Code: "HOSE_TEMPLATE_VISIBILITY_UNSUPPORTED", cause: ErrHoseTemplateInvalid}
			}
			matches++
		}
	}
	if matches != 1 {
		return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
	}
	response, err = c.request(ctx, http.MethodGet, "/api/openapi/v2/specifications/byIds/["+HoseSpecificationOriginalID+"]", nil, token, false, nil)
	if err != nil {
		return result, err
	}
	if len(response.Items) != 1 {
		return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
	}
	var item struct {
		ID            string                         `json:"id"`
		CorporationID string                         `json:"corporationId"`
		Name          string                         `json:"name"`
		State         string                         `json:"state"`
		FlowType      string                         `json:"flowType"`
		Active        *bool                          `json:"active"`
		Visibility    *hoseTemplateVisibility        `json:"visibility"`
		Form          []map[string]hoseTemplateField `json:"form"`
	}
	if common.Unmarshal(response.Items[0], &item) != nil || !strings.HasPrefix(item.ID, HoseSpecificationOriginalID+":") ||
		item.CorporationID != HoseCorporationID || item.Name != HoseSpecificationName || item.State != "PUBLISHED" || item.FlowType != "requisition" || item.Active != nil && !*item.Active {
		return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
	}
	if item.Visibility != nil && (item.Visibility.FullVisible == nil || !*item.Visibility.FullVisible) {
		return result, &HoseError{Code: "HOSE_TEMPLATE_VISIBILITY_UNSUPPORTED", cause: ErrHoseTemplateInvalid}
	}
	result = hoseTemplate{ID: item.ID, Fields: make(map[string]hoseTemplateField)}
	for _, fields := range item.Form {
		if len(fields) != 1 {
			return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
		}
		for name, field := range fields {
			if _, exists := result.Fields[name]; exists {
				return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
			}
			result.Fields[name] = field
		}
	}
	expected := map[string]string{"title": "text", "submitterId": "select", "expenseDepartment": "select", "requisitionMoney": "money", "u_合同金额": "money", "u_备注": "textarea", "noTaxAmount": "money"}
	for name, fieldType := range expected {
		field, exists := result.Fields[name]
		if !exists || field.Type != fieldType && !(name == "u_备注" && field.Type == "text") || field.Optional == nil || *field.Optional {
			return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
		}
	}
	if result.Fields["submitterId"].ValueFrom != "organization.Staff" || result.Fields["expenseDepartment"].ValueFrom != "organization.Department" {
		return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
	}
	for name, field := range result.Fields {
		if field.Optional != nil && !*field.Optional && expected[name] == "" && name != "expenseDate" {
			return result, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
		}
	}
	return result, nil
}

func (c *HoseClient) ValidateTemplate(ctx context.Context, staff HoseStaff) error {
	_, err := c.template(ctx, staff)
	return err
}

type hoseRemoteFlow struct {
	ID            string                       `json:"id"`
	CorporationID string                       `json:"corporationId"`
	Active        bool                         `json:"active"`
	OwnerID       common.RawMessage            `json:"ownerId"`
	State         string                       `json:"state"`
	FormType      string                       `json:"formType"`
	CreateTime    int64                        `json:"createTime"`
	UpdateTime    int64                        `json:"updateTime"`
	Form          map[string]common.RawMessage `json:"form"`
}

func hoseReference(raw common.RawMessage) string {
	var value string
	if common.Unmarshal(raw, &value) == nil {
		return value
	}
	var ref struct {
		ID string `json:"id"`
	}
	if common.Unmarshal(raw, &ref) == nil {
		return ref.ID
	}
	return ""
}

func hoseUSD(raw common.RawMessage) string {
	var money struct {
		Foreign         common.RawMessage `json:"foreign"`
		ForeignStrCode  string            `json:"foreignStrCode"`
		ForeignNumCode  string            `json:"foreignNumCode"`
		ForeignScale    common.RawMessage `json:"foreignScale"`
		Standard        common.RawMessage `json:"standard"`
		StandardStrCode string            `json:"standardStrCode"`
		StandardNumCode string            `json:"standardNumCode"`
		StandardScale   common.RawMessage `json:"standardScale"`
		Rate            common.RawMessage `json:"rate"`
		SysRate         common.RawMessage `json:"sysRate"`
	}
	if common.Unmarshal(raw, &money) != nil || money.ForeignStrCode != "USD" || money.ForeignNumCode != "840" ||
		money.StandardStrCode != "CNY" || money.StandardNumCode != "156" || common.JsonRawMessageToString(money.ForeignScale) != "2" || common.JsonRawMessageToString(money.StandardScale) != "2" {
		return ""
	}
	value := common.JsonRawMessageToString(money.Foreign)
	standardText, rateText, sysRateText := common.JsonRawMessageToString(money.Standard), common.JsonRawMessageToString(money.Rate), common.JsonRawMessageToString(money.SysRate)
	if !hoseDecimalPattern.MatchString(value) || !hoseDecimalPattern.MatchString(standardText) || !hoseRatePattern.MatchString(rateText) || !hoseRatePattern.MatchString(sysRateText) {
		return ""
	}
	amount, err := decimal.NewFromString(value)
	if err != nil || amount.IsNegative() {
		return ""
	}
	standard, standardErr := decimal.NewFromString(standardText)
	rate, rateErr := decimal.NewFromString(rateText)
	sysRate, sysRateErr := decimal.NewFromString(sysRateText)
	if standardErr != nil || rateErr != nil || sysRateErr != nil || !rate.IsPositive() || !sysRate.IsPositive() || !standard.Equal(amount.Mul(rate).Round(2)) {
		return ""
	}
	return amount.StringFixed(2)
}

func normalizeHoseFlow(raw common.RawMessage, staff HoseStaff) (HoseFlow, error) {
	var remote hoseRemoteFlow
	if common.Unmarshal(raw, &remote) != nil {
		return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_RESPONSE", cause: ErrHoseInvalidResponse}
	}
	specificationID := hoseReference(remote.Form["specificationId"])
	ownerID, submitterID := hoseReference(remote.OwnerID), hoseReference(remote.Form["submitterId"])
	if remote.CorporationID != HoseCorporationID || remote.ID == "" || ownerID != staff.ID || submitterID != staff.ID ||
		!strings.HasPrefix(specificationID, HoseSpecificationOriginalID+":") || remote.FormType != "requisition" {
		return HoseFlow{}, &HoseError{Code: "HOSE_SCOPE_MISMATCH", cause: ErrHoseScopeMismatch}
	}
	flow := HoseFlow{
		ID: remote.ID, Code: hoseReference(remote.Form["code"]), OuterCode: hoseReference(remote.Form["outerCode"]),
		Title: hoseReference(remote.Form["title"]), CorporationID: remote.CorporationID, State: remote.State,
		SpecificationID: specificationID, OwnerID: ownerID, SubmitterID: submitterID,
		RequestReason:      strings.TrimSpace(hoseReference(remote.Form["u_备注"])),
		RequestedAmountUSD: hoseUSD(remote.Form["noTaxAmount"]), UsedAmountUSD: hoseUSD(remote.Form["requisitionMoney"]), RemainingAmountUSD: hoseUSD(remote.Form["u_合同金额"]),
		Active: remote.Active, CreatedAt: remote.CreateTime, UpdatedAt: remote.UpdateTime, VerifiedAt: time.Now().Unix(),
	}
	if submittedAt, err := strconv.ParseInt(common.JsonRawMessageToString(remote.Form["submitDate"]), 10, 64); err == nil && submittedAt > 0 {
		flow.SubmittedAt = submittedAt
	}
	if flow.RequestedAmountUSD != "" {
		flow.Currency = "USD"
	}
	if flow.Active && slices.Contains([]string{"approving", "paid", "archived"}, flow.State) && flow.RequestedAmountUSD != "" && flow.RequestedAmountUSD != "0.00" && flow.RequestReason != "" && len(utf16.Encode([]rune(flow.RequestReason))) <= 300 {
		flow.Selectable = true
		flow.Ready = flow.State != "approving"
	} else {
		flow.UnavailableReason = "Hose document is not an eligible submitted USD quota request"
	}
	return flow, nil
}

func (c *HoseClient) ListFlows(ctx context.Context, staff HoseStaff, input HoseListInput) (HoseFlowPage, error) {
	var page HoseFlowPage
	if err := validateHoseStaff(staff); err != nil {
		return page, err
	}
	if input.Start < 0 || input.Count < 1 || input.Count > 100 ||
		input.State != "" && !slices.Contains([]string{"draft", "rejected", "pending", "approving", "paying", "paid", "archived", "sending", "receiving", "receivingExcep"}, input.State) {
		return page, &HoseError{Code: "HOSE_INVALID_REQUEST", cause: ErrHoseRejected}
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return page, err
	}
	query := url.Values{"type": {"requisition"}, "uid": {staff.ID}, "specificationId": {HoseSpecificationOriginalID}, "active": {"true"},
		"start": {strconv.Itoa(input.Start)}, "count": {strconv.Itoa(input.Count)}, "orderBy": {"createTime"}, "orderByType": {"desc"}}
	if input.State != "" {
		query.Set("state", input.State)
	}
	response, err := c.request(ctx, http.MethodGet, "/api/openapi/v1.1/docs/getApplyList", query, token, false, nil)
	if err != nil {
		return page, err
	}
	if response.Items == nil || response.Count == nil || *response.Count < 0 || len(response.Items) > input.Count {
		return page, &HoseError{Code: "HOSE_INVALID_RESPONSE", cause: ErrHoseInvalidResponse}
	}
	page.Items = make([]HoseFlow, 0, len(response.Items))
	for _, raw := range response.Items {
		flow, err := normalizeHoseFlow(raw, staff)
		if err != nil || !flow.Active {
			return HoseFlowPage{}, &HoseError{Code: "HOSE_SCOPE_MISMATCH", cause: ErrHoseScopeMismatch}
		}
		page.Items = append(page.Items, flow)
	}
	page.Total = *response.Count
	page.HasMore = input.Start < page.Total && len(page.Items) < page.Total-input.Start
	return page, nil
}

func (c *HoseClient) GetFlow(ctx context.Context, staff HoseStaff, flowID string) (HoseFlow, error) {
	if !hoseIDPattern.MatchString(flowID) {
		return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_REQUEST", cause: ErrHoseRejected}
	}
	if err := validateHoseStaff(staff); err != nil {
		return HoseFlow{}, err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return HoseFlow{}, err
	}
	response, err := c.request(ctx, http.MethodGet, "/api/openapi/v1.1/flowDetails", url.Values{"flowId": {flowID}}, token, false, nil)
	if err != nil {
		return HoseFlow{}, err
	}
	flow, err := normalizeHoseFlow(response.Value, staff)
	if err != nil {
		return HoseFlow{}, err
	}
	if flow.ID != flowID {
		return HoseFlow{}, &HoseError{Code: "HOSE_SCOPE_MISMATCH", cause: ErrHoseScopeMismatch}
	}
	if flow.State == "pending" || flow.State == "approving" {
		stage, err := c.request(ctx, http.MethodGet, "/api/openapi/v2/flow/data/flowStage/$"+url.PathEscape(flow.ID), nil, token, false, nil)
		if err != nil {
			return flow, err
		}
		var value struct {
			FlowState           string  `json:"flowState"`
			BudgetState         *string `json:"budgetState"`
			CostControlState    *string `json:"costControlState"`
			DataLinkLedgerState *string `json:"dataLinkLedgerState"`
		}
		if string(stage.Value) == "null" || len(stage.Value) == 0 {
			// The stage may disappear as the flow finishes. The next detail read
			// confirms the final state; null alone must not confirm completion.
			flow.Ready, flow.Selectable = false, false
			return flow, nil
		}
		if common.Unmarshal(stage.Value, &value) != nil || value.FlowState != flow.State {
			flow.Ready, flow.Selectable = false, false
			return flow, &HoseError{Code: "HOSE_STAGE_INVALID", cause: ErrHoseInvalidResponse}
		}
		pending := flow.State == "pending"
		for _, state := range []*string{value.BudgetState, value.CostControlState, value.DataLinkLedgerState} {
			if state != nil && *state != "PROCESSED" && *state != "PENDING" {
				return flow, &HoseError{Code: "HOSE_STAGE_INVALID", cause: ErrHoseInvalidResponse}
			}
			pending = pending || state != nil && *state == "PENDING"
		}
		flow.Ready = flow.Selectable && !pending
		flow.Selectable = flow.Ready
	}
	return flow, nil
}

func (c *HoseClient) employeeSession(ctx context.Context, staff HoseStaff) (string, error) {
	if err := validateHoseStaff(staff); err != nil {
		return "", err
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return "", err
	}
	response, err := c.request(ctx, http.MethodPost, "/api/openapi/v1.1/provisional/getProvisionalAuth", nil, token, false,
		map[string]any{"uid": staff.ID, "pageType": "home", "expireDate": 120})
	if err != nil {
		return "", err
	}
	var provisional struct {
		Message string `json:"message"`
	}
	if common.Unmarshal(response.Value, &provisional) != nil {
		return "", &HoseError{Code: "HOSE_INVALID_RESPONSE", cause: ErrHoseInvalidResponse}
	}
	link, err := url.Parse(provisional.Message)
	if err != nil || link.Scheme+"://"+link.Host != HoseBaseURL || link.User != nil || link.Query().Get("ekbCorpId") != HoseCorporationID || link.Query().Get("accessToken") == "" {
		return "", &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	session := link.Query().Get("accessToken")
	// A third-party employee ID can collide across DingTalk corporations.
	// Resolve the originating DingTalk corporation online before trusting it.
	response, err = c.request(ctx, http.MethodGet, "/api/dingtalk/v2/session", url.Values{"dtCorpId": {staff.DingTalkCorpID}, "accessToken": {session}}, "", false, nil)
	if err != nil {
		return "", err
	}
	var binding struct {
		CorporationID string `json:"corporationId"`
		StaffSetting  struct {
			ID string `json:"id"`
		} `json:"staffSetting"`
	}
	if common.Unmarshal(response.Value, &binding) != nil || binding.CorporationID != HoseCorporationID || binding.StaffSetting.ID != staff.ID {
		return "", &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	response, err = c.request(ctx, http.MethodGet, "/api/v1/organization/staffs/me", url.Values{"corpId": {HoseCorporationID}}, session, true, nil)
	if err != nil {
		return "", err
	}
	var me struct {
		ID            string `json:"id"`
		CorporationID string `json:"corporationId"`
		Active        *bool  `json:"active"`
		Staff         *struct {
			ID            string `json:"id"`
			CorporationID string `json:"corporationId"`
			Active        *bool  `json:"active"`
		} `json:"staff"`
	}
	raw := response.Value
	if len(raw) == 0 || string(raw) == "null" {
		raw = response.Raw
	}
	if common.Unmarshal(raw, &me) != nil {
		return "", &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	if me.Staff != nil {
		me.ID, me.CorporationID, me.Active = me.Staff.ID, me.Staff.CorporationID, me.Staff.Active
	}
	if me.ID != staff.ID || me.CorporationID != "" && me.CorporationID != HoseCorporationID || me.Active != nil && !*me.Active {
		return "", &HoseError{Code: "HOSE_INVALID_IDENTITY", cause: ErrHoseInvalidIdentity}
	}
	return session, nil
}

func (c *HoseClient) effectiveUSDRate(ctx context.Context, staff HoseStaff) (decimal.Decimal, error) {
	session, err := c.employeeSession(ctx, staff)
	if err != nil {
		return decimal.Zero, err
	}
	response, err := c.request(ctx, http.MethodGet, "/api/v2/currency/config", url.Values{"corpId": {HoseCorporationID}}, session, true, nil)
	if err != nil {
		return decimal.Zero, err
	}
	var config struct {
		AllowOfficialRate           *bool `json:"allowOfficialRate"`
		UseCustomRateWhenNotSupport *bool `json:"useCustomRateWhenNotSupport"`
	}
	if common.Unmarshal(response.Value, &config) != nil || config.AllowOfficialRate == nil || config.UseCustomRateWhenNotSupport == nil {
		return decimal.Zero, &HoseError{Code: "HOSE_RATE_INVALID", cause: ErrHoseInvalidResponse}
	}
	response, err = c.request(ctx, http.MethodGet, "/api/v2/currency/active/$156", url.Values{"corpId": {HoseCorporationID}}, session, true, nil)
	if err != nil {
		return decimal.Zero, err
	}
	rate := decimal.Zero
	matches := 0
	for _, raw := range response.Items {
		var currency struct {
			StrCode       string `json:"strCode"`
			NumCode       string `json:"numCode"`
			OriginalID    string `json:"originalId"`
			CorporationID string `json:"corporationId"`
			Rate          string `json:"rate"`
			Active        bool   `json:"active"`
		}
		if common.Unmarshal(raw, &currency) != nil || currency.OriginalID != "156" || currency.CorporationID != "" && currency.CorporationID != HoseCorporationID {
			return decimal.Zero, &HoseError{Code: "HOSE_RATE_INVALID", cause: ErrHoseInvalidResponse}
		}
		if currency.StrCode != "USD" || currency.NumCode != "840" || !currency.Active {
			continue
		}
		if !hoseRatePattern.MatchString(currency.Rate) {
			return decimal.Zero, &HoseError{Code: "HOSE_RATE_INVALID", cause: ErrHoseInvalidResponse}
		}
		rate, err = decimal.NewFromString(currency.Rate)
		if err != nil || !rate.IsPositive() {
			return decimal.Zero, &HoseError{Code: "HOSE_RATE_INVALID", cause: ErrHoseInvalidResponse}
		}
		matches++
	}
	if matches != 1 {
		return decimal.Zero, &HoseError{Code: "HOSE_RATE_INVALID", cause: ErrHoseInvalidResponse}
	}
	return rate, nil
}

func (c *HoseClient) CreateAndSubmit(ctx context.Context, staff HoseStaff, input HoseCreateInput) (HoseFlow, error) {
	if err := validateHoseStaff(staff); err != nil {
		return HoseFlow{}, err
	}
	if !hoseOuterPattern.MatchString(input.OuterCode) || strings.TrimSpace(input.Title) == "" || len(utf16.Encode([]rune(input.Title))) > 14 ||
		input.RequestReason != strings.TrimSpace(input.RequestReason) || input.RequestReason == "" || len(utf16.Encode([]rune(input.RequestReason))) > 300 {
		return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_REQUEST", cause: ErrHoseRejected}
	}
	amounts := []string{input.RequestedAmountUSD, input.UsedAmountUSD, input.RemainingAmountUSD}
	for i, amount := range amounts {
		if !hoseDecimalPattern.MatchString(amount) {
			return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_AMOUNT", cause: ErrHoseRejected}
		}
		value, err := decimal.NewFromString(amount)
		if err != nil || value.IsNegative() || i == 0 && !value.IsPositive() {
			return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_AMOUNT", cause: ErrHoseRejected}
		}
		amounts[i] = value.StringFixed(2)
	}
	template, err := c.template(ctx, staff)
	if err != nil {
		return HoseFlow{}, err
	}
	for _, textField := range []struct{ Name, Value string }{{"title", input.Title}, {"u_备注", input.RequestReason}} {
		if limit := template.Fields[textField.Name].MaxLength; limit > 0 && len(utf16.Encode([]rune(textField.Value))) > limit {
			return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_REQUEST", cause: ErrHoseRejected}
		}
	}
	for i, name := range []string{"noTaxAmount", "requisitionMoney", "u_合同金额"} {
		amount, _ := decimal.NewFromString(amounts[i])
		field := template.Fields[name]
		for _, bound := range []struct {
			Raw common.RawMessage
			Min bool
		}{{field.Min, true}, {field.Max, false}} {
			if len(bound.Raw) == 0 || string(bound.Raw) == "null" {
				continue
			}
			boundText := common.JsonRawMessageToString(bound.Raw)
			if !hoseDecimalPattern.MatchString(boundText) {
				return HoseFlow{}, &HoseError{Code: "HOSE_TEMPLATE_INVALID", cause: ErrHoseTemplateInvalid}
			}
			limit, parseErr := decimal.NewFromString(boundText)
			if parseErr != nil || bound.Min && amount.LessThan(limit) || !bound.Min && amount.GreaterThan(limit) {
				if name == "u_合同金额" && amount.IsZero() && bound.Min && parseErr == nil && limit.IsPositive() {
					return HoseFlow{}, &HoseError{Code: "HOSE_TEMPLATE_ZERO_UNSUPPORTED", cause: ErrHoseTemplateInvalid}
				}
				return HoseFlow{}, &HoseError{Code: "HOSE_INVALID_AMOUNT", cause: ErrHoseRejected}
			}
		}
	}
	rate, err := c.effectiveUSDRate(ctx, staff)
	if err != nil {
		return HoseFlow{}, err
	}
	form := map[string]any{"outerCode": input.OuterCode, "title": input.Title, "submitterId": staff.ID, "expenseDepartment": staff.DefaultDepartment,
		"specificationId": template.ID, "u_备注": input.RequestReason}
	if _, exists := template.Fields["expenseDate"]; exists {
		form["expenseDate"] = time.Now().UnixMilli()
	}
	for i, name := range []string{"noTaxAmount", "requisitionMoney", "u_合同金额"} {
		amount, _ := decimal.NewFromString(amounts[i])
		form[name] = map[string]any{"foreign": amount.StringFixed(2), "foreignNumCode": "840", "foreignScale": 2, "foreignStrCode": "USD", "foreignSymbol": "$", "foreignUnit": "美元",
			"rate": rate.String(), "sysRate": rate.String(), "standard": amount.Mul(rate).Round(2).StringFixed(2), "standardNumCode": "156", "standardScale": 2, "standardStrCode": "CNY", "standardSymbol": "¥", "standardUnit": "元"}
	}
	token, err := c.accessToken(ctx)
	if err != nil {
		return HoseFlow{}, err
	}
	calculation, err := c.request(ctx, http.MethodPost, "/api/openapi/flow/unify/calculation", nil, token, false,
		map[string]any{"form": form, "needSubmit": false, "needSaveDraft": true, "onlyCalculate": true, "urgent": false})
	if err != nil {
		return HoseFlow{}, err
	}
	calculated := calculation.Flow
	if len(calculated) == 0 {
		calculated = calculation.Value
	}
	var computed hoseRemoteFlow
	if common.Unmarshal(calculated, &computed) != nil || computed.CorporationID != HoseCorporationID || hoseReference(computed.OwnerID) != staff.ID ||
		hoseReference(computed.Form["submitterId"]) != staff.ID || hoseReference(computed.Form["specificationId"]) != template.ID ||
		hoseReference(computed.Form["outerCode"]) != input.OuterCode || hoseReference(computed.Form["title"]) != input.Title ||
		hoseReference(computed.Form["expenseDepartment"]) != staff.DefaultDepartment ||
		hoseReference(computed.Form["u_备注"]) != input.RequestReason || hoseUSD(computed.Form["noTaxAmount"]) != amounts[0] ||
		hoseUSD(computed.Form["requisitionMoney"]) != amounts[1] || hoseUSD(computed.Form["u_合同金额"]) != amounts[2] {
		return HoseFlow{}, &HoseError{Code: "HOSE_CALCULATION_CHANGED", cause: ErrHoseRejected}
	}
	// Exactly one business write. Unknown results require explicit follow-up;
	// a failed response must never cause a second creation request.
	created, _ := c.request(ctx, http.MethodPost, "/api/openapi/flow/unify/calculation", nil, token, false,
		map[string]any{"form": form, "needSubmit": true, "needSaveDraft": true, "onlyCalculate": false, "urgent": false})
	var acknowledged hoseRemoteFlow
	_ = common.Unmarshal(created.Flow, &acknowledged)
	if acknowledged.ID == "" {
		return HoseFlow{}, &HoseError{Code: "HOSE_RESULT_UNCERTAIN", Uncertain: true, cause: ErrHoseUncertain}
	}
	var observed HoseFlow
	for attempt := range 3 {
		observed, err = c.GetFlow(ctx, staff, acknowledged.ID)
		if err == nil {
			if observed.OuterCode != input.OuterCode || observed.SpecificationID != template.ID || observed.RequestedAmountUSD != amounts[0] || observed.UsedAmountUSD != amounts[1] ||
				observed.RemainingAmountUSD != amounts[2] || observed.RequestReason != input.RequestReason {
				return observed, &HoseError{Code: "HOSE_SAVED_WITH_DRIFT", FlowID: observed.ID, cause: ErrHoseRejected}
			}
			if observed.Ready {
				return observed, nil
			}
			if observed.State != "pending" && observed.State != "approving" {
				return observed, &HoseError{Code: "HOSE_SUBMISSION_FAILED", FlowID: observed.ID, cause: ErrHoseRejected}
			}
		} else if errors.Is(err, ErrHoseScopeMismatch) || errors.Is(err, ErrHoseInvalidIdentity) {
			return observed, &HoseError{Code: "HOSE_SCOPE_MISMATCH", FlowID: acknowledged.ID, cause: ErrHoseScopeMismatch}
		}
		if attempt < 2 {
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return observed, &HoseError{Code: "HOSE_RESULT_UNCERTAIN", FlowID: acknowledged.ID, Uncertain: true, cause: ErrHoseUncertain}
			case <-timer.C:
			}
		}
	}
	if err == nil && observed.ID != "" {
		return observed, nil
	}
	return observed, &HoseError{Code: "HOSE_RESULT_UNCERTAIN", FlowID: acknowledged.ID, Uncertain: true, cause: ErrHoseUncertain}
}
