package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"
	"github.com/tidwall/gjson"

	"github.com/gin-gonic/gin"
)

type testResult struct {
	context       *gin.Context
	relayInfo     *relaycommon.RelayInfo
	localErr      error
	newAPIError   *types.NewAPIError
	runtimeConfig *channelTestRuntimeSummary
}

// channelKeyFromTestResult 安全读取测试上下文里的渠道密钥。
// 部分早退分支（不支持的渠道类型、用户缓存读取失败）不会创建 context，
// 直接解引用会 panic 并中断整个巡检循环，后续渠道再也不会被测试。
func channelKeyFromTestResult(result testResult) string {
	if result.context == nil {
		return ""
	}
	return common.GetContextKeyString(result.context, constant.ContextKeyChannelKey)
}

const responsesCompactChannelTestCapabilityError = "OpenAI Responses Compact is disabled on this channel."

func normalizeChannelTestEndpoint(channel *model.Channel, modelName, endpointType string) string {
	normalized := strings.TrimSpace(endpointType)
	if normalized != "" {
		return normalized
	}
	if strings.HasSuffix(modelName, ratio_setting.CompactModelSuffix) {
		return string(constant.EndpointTypeOpenAIResponseCompact)
	}
	if channel != nil && channel.Type == constant.ChannelTypeCodex {
		return string(constant.EndpointTypeOpenAIResponse)
	}
	return normalized
}

func resolveChannelTestUserID(c *gin.Context) (int, error) {
	if c != nil {
		if userID := c.GetInt("id"); userID > 0 {
			return userID, nil
		}
	}

	var rootUser model.User
	if err := model.DB.Select("id").Where("role = ?", common.RoleRootUser).First(&rootUser).Error; err != nil {
		return 0, fmt.Errorf("failed to resolve channel test user: %w", err)
	}
	if rootUser.Id == 0 {
		return 0, errors.New("failed to resolve channel test user")
	}
	return rootUser.Id, nil
}

func testChannel(channel *model.Channel, testModel string, endpointType string, isStream bool) testResult {
	return testChannelWithOptions(channel, testModel, endpointType, isStream, defaultChannelTestOptions())
}

func testChannelWithOptions(channel *model.Channel, testModel string, endpointType string, isStream bool, options channelTestOptions) (result testResult) {
	testUserID, err := resolveChannelTestUserID(nil)
	if err != nil {
		return testResult{
			localErr: err,
		}
	}
	return testChannelWithOptionsForUser(channel, testUserID, testModel, endpointType, isStream, options)
}

func testChannelWithOptionsForUser(channel *model.Channel, testUserID int, testModel string, endpointType string, isStream bool, options channelTestOptions) (result testResult) {
	if testUserID <= 0 {
		return testResult{
			localErr: errors.New("invalid channel test user id"),
		}
	}
	options = normalizeChannelTestOptions(options)
	var c *gin.Context
	var info *relaycommon.RelayInfo
	var runtimeSummary *channelTestRuntimeSummary
	defer func() {
		finalizeChannelTestRuntimeSummary(runtimeSummary, c, info)
		result.runtimeConfig = runtimeSummary
		result.relayInfo = info
	}()

	tik := time.Now()
	var unsupportedTestChannelTypes = []int{
		constant.ChannelTypeMidjourney,
		constant.ChannelTypeMidjourneyPlus,
		constant.ChannelTypeSunoAPI,
		constant.ChannelTypeKling,
		constant.ChannelTypeJimeng,
		constant.ChannelTypeDoubaoVideo,
		constant.ChannelTypeVidu,
	}
	if lo.Contains(unsupportedTestChannelTypes, channel.Type) {
		channelTypeName := constant.GetChannelTypeName(channel.Type)
		return testResult{
			localErr: fmt.Errorf("%s channel test is not supported", channelTypeName),
		}
	}
	w := httptest.NewRecorder()
	createdContext, _ := gin.CreateTestContext(w)
	c = createdContext

	testModel = strings.TrimSpace(testModel)
	if testModel == "" {
		if channel.TestModel != nil && *channel.TestModel != "" {
			testModel = strings.TrimSpace(*channel.TestModel)
		} else {
			models := channel.GetModels()
			if len(models) > 0 {
				testModel = strings.TrimSpace(models[0])
			}
			if testModel == "" {
				testModel = "gpt-4o-mini"
			}
		}
	}

	endpointType = normalizeChannelTestEndpoint(channel, testModel, endpointType)

	requestPath := "/v1/chat/completions"

	// 如果指定了端点类型，使用指定的端点类型
	if endpointType != "" {
		if endpointInfo, ok := common.GetDefaultEndpointInfo(constant.EndpointType(endpointType)); ok {
			requestPath = endpointInfo.Path
		}
	} else {
		// 如果没有指定端点类型，使用原有的自动检测逻辑

		if strings.Contains(strings.ToLower(testModel), "rerank") {
			requestPath = "/v1/rerank"
		}

		// 先判断是否为 Embedding 模型
		if strings.Contains(strings.ToLower(testModel), "embedding") ||
			strings.HasPrefix(testModel, "m3e") || // m3e 系列模型
			strings.Contains(testModel, "bge-") || // bge 系列模型
			strings.Contains(testModel, "embed") ||
			channel.Type == constant.ChannelTypeMokaAI { // 其他 embedding 模型
			requestPath = "/v1/embeddings" // 修改请求路径
		}

		// VolcEngine 图像生成模型
		if channel.Type == constant.ChannelTypeVolcEngine && strings.Contains(testModel, "seedream") {
			requestPath = "/v1/images/generations"
		}

		// responses-only models
		if strings.Contains(strings.ToLower(testModel), "codex") {
			requestPath = "/v1/responses"
		}

		// responses compaction models (must use /v1/responses/compact)
		if strings.HasSuffix(testModel, ratio_setting.CompactModelSuffix) {
			requestPath = "/v1/responses/compact"
		}
	}
	if strings.HasPrefix(requestPath, "/v1/responses/compact") {
		testModel = ratio_setting.WithCompactModelSuffix(testModel)
	}

	c.Request = &http.Request{
		Method: "POST",
		URL:    &url.URL{Path: requestPath}, // 使用动态路径
		Body:   nil,
		Header: make(http.Header),
	}
	applyChannelTestSourceHeaders(c, options.SourceHeaders)
	runtimeSummary = buildChannelTestRuntimeSummary(channel, options, testModel, endpointType, requestPath, isStream)
	runtimeChannel, err := buildChannelForTestOptions(channel, options)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeChannelParamOverrideInvalid),
		}
	}
	channel = runtimeChannel

	cache, err := model.GetUserCache(testUserID)
	if err != nil {
		return testResult{
			localErr:    err,
			newAPIError: nil,
		}
	}
	cache.WriteContext(c)
	c.Set("id", testUserID)

	//c.Request.Header.Set("Authorization", "Bearer "+channel.Key)
	c.Request.Header.Set("Content-Type", "application/json")
	if options.UseHeaderConfig {
		profileID, err := prepareChannelTestRequestHeaders(c, channel)
		if err != nil {
			return testResult{
				context:     c,
				localErr:    err,
				newAPIError: types.NewError(err, types.ErrorCodeChannelHeaderOverrideInvalid),
			}
		}
		if profileID != "" && runtimeSummary != nil {
			runtimeSummary.HeaderProfileID = profileID
		}
	}
	c.Set("channel", channel.Type)
	c.Set("base_url", channel.GetBaseURL())
	group, _ := model.GetUserGroup(testUserID, false)
	c.Set("group", group)

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, testModel)
	if newAPIError != nil {
		return testResult{
			context:     c,
			localErr:    newAPIError,
			newAPIError: newAPIError,
		}
	}
	// Channel tests use an explicitly selected channel and call the adaptor
	// directly, so they do not pass through the normal relay selector. Apply the
	// same attempt-scoped concurrency lease and strict 429 semantics here.
	acquired, concurrencyErr := acquireSelectedChannelConcurrency(c, channel, true)
	if concurrencyErr != nil {
		return testResult{
			context:     c,
			localErr:    concurrencyErr,
			newAPIError: concurrencyErr,
		}
	}
	if !acquired {
		return testResult{
			context:  c,
			localErr: errors.New("channel concurrency limit reached"),
			newAPIError: types.NewErrorWithStatusCode(
				errors.New("channel concurrency limit reached"),
				types.ErrorCodeChannelConcurrencyExceeded,
				http.StatusTooManyRequests,
				types.ErrOptionWithSkipRetry(),
			),
		}
	}
	defer service.ReleaseChannelConcurrency(c)

	// Determine relay format based on endpoint type or request path
	var relayFormat types.RelayFormat
	if endpointType != "" {
		// 根据指定的端点类型设置 relayFormat
		switch constant.EndpointType(endpointType) {
		case constant.EndpointTypeOpenAI:
			relayFormat = types.RelayFormatOpenAI
		case constant.EndpointTypeOpenAIResponse:
			relayFormat = types.RelayFormatOpenAIResponses
		case constant.EndpointTypeOpenAIResponseCompact:
			relayFormat = types.RelayFormatOpenAIResponsesCompaction
		case constant.EndpointTypeAnthropic:
			relayFormat = types.RelayFormatClaude
		case constant.EndpointTypeGemini:
			relayFormat = types.RelayFormatGemini
		case constant.EndpointTypeJinaRerank:
			relayFormat = types.RelayFormatRerank
		case constant.EndpointTypeImageGeneration:
			relayFormat = types.RelayFormatOpenAIImage
		case constant.EndpointTypeEmbeddings:
			relayFormat = types.RelayFormatEmbedding
		default:
			relayFormat = types.RelayFormatOpenAI
		}
	} else {
		// 根据请求路径自动检测
		relayFormat = types.RelayFormatOpenAI
		if c.Request.URL.Path == "/v1/embeddings" {
			relayFormat = types.RelayFormatEmbedding
		}
		if c.Request.URL.Path == "/v1/images/generations" {
			relayFormat = types.RelayFormatOpenAIImage
		}
		if c.Request.URL.Path == "/v1/messages" {
			relayFormat = types.RelayFormatClaude
		}
		if strings.Contains(c.Request.URL.Path, "/v1beta/models") {
			relayFormat = types.RelayFormatGemini
		}
		if c.Request.URL.Path == "/v1/rerank" || c.Request.URL.Path == "/rerank" {
			relayFormat = types.RelayFormatRerank
		}
		if c.Request.URL.Path == "/v1/responses" {
			relayFormat = types.RelayFormatOpenAIResponses
		}
		if strings.HasPrefix(c.Request.URL.Path, "/v1/responses/compact") {
			relayFormat = types.RelayFormatOpenAIResponsesCompaction
		}
	}

	request := buildTestRequest(testModel, endpointType, channel, isStream, options)

	info, err = relaycommon.GenRelayInfo(c, relayFormat, request, nil)

	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeGenRelayInfoFailed),
		}
	}

	info.IsChannelTest = true
	info.InitChannelMeta(c)

	err = attachTestBillingRequestInput(info, request)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeJsonMarshalFailed),
		}
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeChannelModelMappedError),
		}
	}
	// 处置清单第 15 项（12.19）：思考等级后缀填充器（上游
	// controller/channel-test.go:262 的对应落点）。
	if err := helper.ApplyReasoningModelSuffix(c, info, request); err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewErrorWithStatusCode(err, types.ErrorCodeConvertRequestFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry()),
		}
	}

	testModel = info.UpstreamModelName
	// 更新请求中的模型名称
	request.SetModelName(testModel)

	request, err = applyChannelTestProtocolStrategy(c, info, request, options)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeInvalidRequest),
		}
	}
	if err = validateChannelTestOpaqueReplay(info, request); err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeInvalidRequest),
		}
	}

	apiType, _ := common.ChannelType2APIType(channel.Type)
	if info.RelayMode == relayconstant.RelayModeResponsesCompact &&
		apiType != constant.APITypeOpenAI &&
		apiType != constant.APITypeCodex {
		return testResult{
			context:     c,
			localErr:    fmt.Errorf("responses compaction test only supports openai/codex channels, got api type %d", apiType),
			newAPIError: types.NewError(fmt.Errorf("unsupported api type: %d", apiType), types.ErrorCodeInvalidApiType),
		}
	}
	adaptor := relay.GetAdaptor(apiType)
	if adaptor == nil {
		return testResult{
			context:     c,
			localErr:    fmt.Errorf("invalid api type: %d, adaptor is nil", apiType),
			newAPIError: types.NewError(fmt.Errorf("invalid api type: %d, adaptor is nil", apiType), types.ErrorCodeInvalidApiType),
		}
	}

	//// 创建一个用于日志的 info 副本，移除 ApiKey
	//logInfo := info
	//logInfo.ApiKey = ""
	common.SysLog(fmt.Sprintf("testing channel %d with model %s , info %+v ", channel.Id, testModel, info.ToString()))

	priceData, err := helper.ModelPriceHelper(c, info, 0, request.GetTokenCountMeta())
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest)),
		}
	}

	adaptor.Init(info)

	var convertedRequest any
	// 根据 RelayMode 选择正确的转换函数
	switch info.RelayMode {
	case relayconstant.RelayModeEmbeddings:
		// Embedding 请求 - request 已经是正确的类型
		if embeddingReq, ok := request.(*dto.EmbeddingRequest); ok {
			convertedRequest, err = adaptor.ConvertEmbeddingRequest(c, info, *embeddingReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid embedding request type"),
				newAPIError: types.NewError(errors.New("invalid embedding request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeImagesGenerations:
		// 图像生成请求 - request 已经是正确的类型
		if imageReq, ok := request.(*dto.ImageRequest); ok {
			convertedRequest, err = adaptor.ConvertImageRequest(c, info, *imageReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid image request type"),
				newAPIError: types.NewError(errors.New("invalid image request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeRerank:
		// Rerank 请求 - request 已经是正确的类型
		if rerankReq, ok := request.(*dto.RerankRequest); ok {
			convertedRequest, err = adaptor.ConvertRerankRequest(c, info.RelayMode, *rerankReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid rerank request type"),
				newAPIError: types.NewError(errors.New("invalid rerank request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeResponses:
		// Response 请求 - request 已经是正确的类型
		if responseReq, ok := request.(*dto.OpenAIResponsesRequest); ok {
			convertedRequest, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *responseReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid response request type"),
				newAPIError: types.NewError(errors.New("invalid response request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	case relayconstant.RelayModeResponsesCompact:
		// Response compaction request - convert to OpenAIResponsesRequest before adapting
		switch req := request.(type) {
		case *dto.OpenAIResponsesCompactionRequest:
			responsesReq := req.ToResponsesRequest()
			if responsesReq == nil {
				return testResult{
					context:     c,
					localErr:    errors.New("invalid response compaction request type"),
					newAPIError: types.NewError(errors.New("invalid response compaction request type"), types.ErrorCodeConvertRequestFailed),
				}
			}
			convertedRequest, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *responsesReq)
		case *dto.OpenAIResponsesRequest:
			convertedRequest, err = adaptor.ConvertOpenAIResponsesRequest(c, info, *req)
		default:
			return testResult{
				context:     c,
				localErr:    errors.New("invalid response compaction request type"),
				newAPIError: types.NewError(errors.New("invalid response compaction request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	default:
		// Chat/Completion 等其他请求类型
		if generalReq, ok := request.(*dto.GeneralOpenAIRequest); ok {
			convertedRequest, err = adaptor.ConvertOpenAIRequest(c, info, generalReq)
		} else {
			return testResult{
				context:     c,
				localErr:    errors.New("invalid general request type"),
				newAPIError: types.NewError(errors.New("invalid general request type"), types.ErrorCodeConvertRequestFailed),
			}
		}
	}

	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeConvertRequestFailed),
		}
	}
	jsonData, err := common.Marshal(convertedRequest)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeJsonMarshalFailed),
		}
	}

	jsonData, err = relaycommon.RemoveDisabledFields(jsonData, info.ChannelOtherSettings, false)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewError(err, types.ErrorCodeConvertRequestFailed),
		}
	}

	if len(info.ParamOverride) > 0 {
		jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
		if err != nil {
			if fixedErr, ok := relaycommon.AsParamOverrideReturnError(err); ok {
				return testResult{
					context:     c,
					localErr:    fixedErr,
					newAPIError: relaycommon.NewAPIErrorFromParamOverride(fixedErr),
				}
			}
			return testResult{
				context:     c,
				localErr:    err,
				newAPIError: types.NewError(err, types.ErrorCodeChannelParamOverrideInvalid),
			}
		}
	}
	if !options.UseHeaderConfig {
		info.RuntimeHeadersOverride = map[string]interface{}{}
		info.UseRuntimeHeadersOverride = true
	}

	requestBody := bytes.NewBuffer(jsonData)
	c.Request.Body = io.NopCloser(bytes.NewBuffer(jsonData))
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError),
		}
	}
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		if httpResp.StatusCode != http.StatusOK {
			err := service.RelayErrorHandler(c.Request.Context(), httpResp, true)
			common.SysError(fmt.Sprintf(
				"channel test bad response: channel_id=%d name=%s type=%d model=%s endpoint_type=%s status=%d err=%s",
				channel.Id,
				channel.Name,
				channel.Type,
				testModel,
				endpointType,
				httpResp.StatusCode,
				common.LocalLogPreview(err.MaskSensitiveErrorWithStatusCode()),
			))
			return testResult{
				context:     c,
				localErr:    err,
				newAPIError: types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError),
			}
		}
	}
	usageA, respErr := adaptor.DoResponse(c, httpResp, info)
	if respErr != nil {
		return testResult{
			context:     c,
			localErr:    respErr,
			newAPIError: respErr,
		}
	}
	usage, usageErr := coerceTestUsage(usageA, isStream, info.GetEstimatePromptTokens())
	if usageErr != nil {
		return testResult{
			context:     c,
			localErr:    usageErr,
			newAPIError: types.NewOpenAIError(usageErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError),
		}
	}
	httpResult := w.Result()
	respBody, err := readTestResponseBody(httpResult.Body, isStream)
	if err != nil {
		return testResult{
			context:     c,
			localErr:    err,
			newAPIError: types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError),
		}
	}
	if bodyErr := detectErrorFromTestResponseBody(respBody); bodyErr != nil {
		return testResult{
			context:     c,
			localErr:    bodyErr,
			newAPIError: types.NewOpenAIError(bodyErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError),
		}
	}
	info.SetEstimatePromptTokens(usage.PromptTokens)

	quota, tieredResult := settleTestQuota(info, priceData, usage)
	tok := time.Now()
	milliseconds := tok.Sub(tik).Milliseconds()
	consumedTime := float64(milliseconds) / 1000.0
	other := buildTestLogOther(c, info, priceData, usage, tieredResult)
	model.RecordConsumeLog(c, testUserID, model.RecordConsumeLogParams{
		ChannelId:        channel.Id,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		ModelName:        info.OriginModelName,
		TokenName:        "模型测试",
		Quota:            quota,
		Content:          "模型测试",
		UseTimeSeconds:   int(consumedTime),
		IsStream:         info.IsStream,
		Group:            info.UsingGroup,
		Other:            other,
	})
	common.SysLog(formatChannelTestResponseLog(channel.Id, httpResult.StatusCode, len(respBody)))
	return testResult{
		context:     c,
		localErr:    nil,
		newAPIError: nil,
	}
}

func applyChannelTestSourceHeaders(c *gin.Context, headers map[string]string) {
	if c == nil || c.Request == nil || len(headers) == 0 {
		return
	}
	if c.Request.Header == nil {
		c.Request.Header = make(http.Header)
	}
	for key, value := range headers {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" || isSensitiveChannelTestSourceHeader(key) {
			continue
		}
		c.Request.Header.Set(key, value)
	}
}

func attachTestBillingRequestInput(info *relaycommon.RelayInfo, request dto.Request) error {
	if info == nil {
		return nil
	}

	input, err := helper.BuildBillingExprRequestInputFromRequest(request, info.RequestHeaders)
	if err != nil {
		return err
	}
	info.BillingRequestInput = &input
	return nil
}

func settleTestQuota(info *relaycommon.RelayInfo, priceData hosttypes.PriceData, usage *dto.Usage) (int, *billingexpr.TieredResult) {
	if usage != nil && info != nil && info.TieredBillingSnapshot != nil {
		isClaudeUsageSemantic := usage.UsageSemantic == "anthropic" || info.GetFinalRequestRelayFormat() == types.RelayFormatClaude
		usedVars := billingexpr.UsedVars(info.TieredBillingSnapshot.ExprString)
		if ok, quota, result := service.TryTieredSettle(info, service.BuildTieredTokenParams(usage, isClaudeUsageSemantic, usedVars)); ok {
			return quota, result
		}
	}

	quota := 0
	if !priceData.UsePrice {
		quota = calculateChannelTestStandardQuota(info, priceData, usage)
		if usage != nil && usage.PromptTokens+usage.CompletionTokens != 0 &&
			priceData.ModelRatio*priceData.GroupRatioInfo.GroupRatio != 0 && quota <= 0 {
			quota = 1
		}
		return quota, nil
	}

	return int(priceData.ModelPrice * common.QuotaPerUnit), nil
}

func calculateChannelTestStandardQuota(info *relaycommon.RelayInfo, priceData hosttypes.PriceData, usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	isClaudeUsageSemantic := usage.UsageSemantic == "anthropic"
	if info != nil && info.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		isClaudeUsageSemantic = true
	}

	baseTokens := float64(usage.PromptTokens)
	cacheTokens := float64(usage.PromptTokensDetails.CachedTokens)
	cacheCreationTokens := float64(usage.PromptTokensDetails.CachedCreationTokens)
	hasCacheCreationSplit := usage.ClaudeCacheCreation5mTokens > 0 || usage.ClaudeCacheCreation1hTokens > 0

	cachedTokensWithRatio := cacheTokens * priceData.CacheRatio
	cacheCreationWithRatio := 0.0
	if !isClaudeUsageSemantic {
		baseTokens -= cacheTokens
		baseTokens -= cacheCreationTokens
	}
	if hasCacheCreationSplit {
		// 与 service/text_quota.go 同口径：拆分存在时按 TTL 倍率计价，
		// 不因 UsageSemantic=openai 退回单一 5m 倍率。
		remaining := cacheCreationTokens - float64(usage.ClaudeCacheCreation5mTokens) - float64(usage.ClaudeCacheCreation1hTokens)
		if remaining < 0 {
			remaining = 0
		}
		cacheCreationWithRatio = remaining*priceData.CacheCreationRatio +
			float64(usage.ClaudeCacheCreation5mTokens)*priceData.CacheCreation5mRatio +
			float64(usage.ClaudeCacheCreation1hTokens)*priceData.CacheCreation1hRatio
	} else {
		cacheCreationWithRatio = cacheCreationTokens * priceData.CacheCreationRatio
	}

	quota := baseTokens + cachedTokensWithRatio + cacheCreationWithRatio +
		float64(usage.CompletionTokens)*priceData.CompletionRatio
	quota *= priceData.ModelRatio * priceData.GroupRatioInfo.GroupRatio
	for _, ratio := range priceData.OtherRatios {
		quota *= ratio
	}
	if usage.PromptTokens+usage.CompletionTokens == 0 {
		return 0
	}
	return int(math.Round(quota))
}

func buildTestLogOther(c *gin.Context, info *relaycommon.RelayInfo, priceData hosttypes.PriceData, usage *dto.Usage, tieredResult *billingexpr.TieredResult) map[string]interface{} {
	other := service.GenerateTextOtherInfo(c, info, priceData.ModelRatio, priceData.GroupRatioInfo.GroupRatio, priceData.CompletionRatio,
		usage.PromptTokensDetails.CachedTokens, priceData.CacheRatio, priceData.ModelPrice, priceData.GroupRatioInfo.GroupSpecialRatio)
	appendChannelTestCacheCreationLogInfo(other, priceData, usage)
	if tieredResult != nil {
		service.InjectTieredBillingInfo(other, info, tieredResult)
	}
	return other
}

func appendChannelTestCacheCreationLogInfo(other map[string]interface{}, priceData hosttypes.PriceData, usage *dto.Usage) {
	if other == nil || usage == nil {
		return
	}
	if usage.PromptTokensDetails.CachedCreationTokens > 0 {
		other["cache_creation_tokens"] = usage.PromptTokensDetails.CachedCreationTokens
		other["cache_creation_ratio"] = priceData.CacheCreationRatio
	}
	if usage.ClaudeCacheCreation5mTokens > 0 {
		other["cache_creation_tokens_5m"] = usage.ClaudeCacheCreation5mTokens
		other["cache_creation_ratio_5m"] = priceData.CacheCreation5mRatio
	}
	if usage.ClaudeCacheCreation1hTokens > 0 {
		other["cache_creation_tokens_1h"] = usage.ClaudeCacheCreation1hTokens
		other["cache_creation_ratio_1h"] = priceData.CacheCreation1hRatio
	}
	cacheWriteTokens := channelTestCacheWriteTokensTotal(usage)
	if cacheWriteTokens > 0 {
		other["cache_write_tokens"] = cacheWriteTokens
	}
}

func channelTestCacheWriteTokensTotal(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	total := usage.PromptTokensDetails.CachedCreationTokens
	splitTotal := usage.ClaudeCacheCreation5mTokens + usage.ClaudeCacheCreation1hTokens
	if splitTotal > total {
		return splitTotal
	}
	return total
}

func coerceTestUsage(usageAny any, isStream bool, estimatePromptTokens int) (*dto.Usage, error) {
	switch u := usageAny.(type) {
	case *dto.Usage:
		return u, nil
	case dto.Usage:
		return &u, nil
	case nil:
		if !isStream {
			return nil, errors.New("usage is nil")
		}
		usage := &dto.Usage{
			PromptTokens: estimatePromptTokens,
		}
		usage.TotalTokens = usage.PromptTokens
		return usage, nil
	default:
		if !isStream {
			return nil, fmt.Errorf("invalid usage type: %T", usageAny)
		}
		usage := &dto.Usage{
			PromptTokens: estimatePromptTokens,
		}
		usage.TotalTokens = usage.PromptTokens
		return usage, nil
	}
}

func readTestResponseBody(body io.ReadCloser, isStream bool) ([]byte, error) {
	defer func() { _ = body.Close() }()
	const maxStreamLogBytes = 8 << 10
	if isStream {
		return io.ReadAll(io.LimitReader(body, maxStreamLogBytes))
	}
	return io.ReadAll(body)
}

func detectErrorFromTestResponseBody(respBody []byte) error {
	// BOM 不在 TrimSpace 的空白集里，不剥离会让首行 data: 前缀判定失败，
	// 上游在流里回报的错误不会被识别。
	b := bytes.TrimSpace(bytes.TrimPrefix(respBody, []byte("\xef\xbb\xbf")))
	if len(b) == 0 {
		return nil
	}
	if message := detectErrorMessageFromJSONBytes(b); message != "" {
		return fmt.Errorf("upstream error: %s", message)
	}

	for _, line := range bytes.Split(b, []byte{'\n'}) {
		line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("\xef\xbb\xbf")))
		if len(line) == 0 {
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}
		if message := detectErrorMessageFromJSONBytes(payload); message != "" {
			return fmt.Errorf("upstream error: %s", message)
		}
	}

	return nil
}

func detectErrorMessageFromJSONBytes(jsonBytes []byte) string {
	if len(jsonBytes) == 0 {
		return ""
	}
	if jsonBytes[0] != '{' && jsonBytes[0] != '[' {
		return ""
	}
	errVal := gjson.GetBytes(jsonBytes, "error")
	if !errVal.Exists() || errVal.Type == gjson.Null {
		return ""
	}

	message := gjson.GetBytes(jsonBytes, "error.message").String()
	if message == "" {
		message = gjson.GetBytes(jsonBytes, "error.error.message").String()
	}
	if message == "" && errVal.Type == gjson.String {
		message = errVal.String()
	}
	if message == "" {
		message = errVal.Raw
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return "upstream returned error payload"
	}
	return message
}

func buildChannelTestResponsesInput(prompt string) json.RawMessage {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		prompt = channelTestDefaultPrompt
	}
	payload := []map[string]string{
		{
			"role":    "user",
			"content": prompt,
		},
	}
	raw, err := common.Marshal(payload)
	if err != nil {
		return json.RawMessage(`[{"role":"user","content":"hi"}]`)
	}
	return json.RawMessage(raw)
}

func applyChannelTestProtocolStrategy(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request, options channelTestOptions) (dto.Request, error) {
	options = normalizeChannelTestOptions(options)
	if info == nil {
		return request, errors.New("relay info is nil")
	}
	explicitChatProtocol := options.ResponseProtocol == channelTestResponseProtocolChatCompletions
	var conversionRule *model_setting.ProtocolConversionRule
	var conversionOptions service.ResponsesChatCompatibilityOptions
	if !explicitChatProtocol {
		var err error
		conversionRule, err = findChannelTestResponsesViaChatRule(info, request)
		if err != nil {
			return request, err
		}
		if conversionRule == nil {
			return request, nil
		}
		conversionOptions = channelTestResponsesChatOptionsFromRule(conversionRule)
	}
	if explicitChatProtocol && info.RelayMode != relayconstant.RelayModeResponses && info.RelayMode != relayconstant.RelayModeResponsesCompact {
		return request, fmt.Errorf("response protocol %q only supports responses endpoints", options.ResponseProtocol)
	}
	if explicitChatProtocol || conversionRule != nil {
		// Check before Responses -> Chat conversion. The conversion drops the
		// original reasoning item, so a post-conversion check cannot detect it.
		if err := rejectChannelTestOpaqueReplayForChat(info, request); err != nil {
			return request, err
		}
	}
	if !explicitChatProtocol && info.RelayMode == relayconstant.RelayModeResponsesCompact {
		responsesReq, ok := request.(*dto.OpenAIResponsesCompactionRequest)
		if !ok || responsesReq == nil {
			return request, fmt.Errorf("invalid response compaction request type: %T", request)
		}
		convertedResponsesReq := responsesReq.ToResponsesRequest()
		if convertedResponsesReq == nil {
			return request, fmt.Errorf("invalid response compaction request type: %T", request)
		}
		if err := validateChannelTestOpaqueReplay(info, request); err != nil {
			return request, err
		}
		converted, applied, visibleOnly, applyInfo, err := service.ApplySyntheticCompactStateOrVisibleOnlyWithInfo(relaycommon.GinRequestContext(c), service.SyntheticCompactScopeFromSource(info), *convertedResponsesReq)
		service.SetSyntheticCompactApplyInfo(c, applyInfo)
		if err != nil {
			return request, err
		}
		if applied || visibleOnly {
			request = &converted
		}
		explicitChatProtocol = true
	}
	if !explicitChatProtocol && info.RelayMode != relayconstant.RelayModeResponses {
		return request, nil
	}

	var responsesReq *dto.OpenAIResponsesRequest
	switch req := request.(type) {
	case *dto.OpenAIResponsesRequest:
		responsesReq = req
	case *dto.OpenAIResponsesCompactionRequest:
		responsesReq = req.ToResponsesRequest()
	default:
		return request, fmt.Errorf("invalid response request type: %T", request)
	}

	chatReq, err := service.ResponsesRequestToChatCompletionsRequestWithOptions(responsesReq, conversionOptions)
	if err != nil {
		return request, err
	}
	if options.MaxTokens != nil && chatReq.MaxTokens == nil {
		chatReq.MaxTokens = common.GetPointer(*options.MaxTokens)
	}

	info.AppendRequestConversion(types.RelayFormatOpenAI)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	info.RequestURLPath = "/v1/chat/completions"
	info.Request = chatReq
	if c != nil && c.Request != nil && c.Request.URL != nil {
		c.Request.URL.Path = "/v1/chat/completions"
	}
	return chatReq, nil
}

func findChannelTestResponsesViaChatRule(info *relaycommon.RelayInfo, request dto.Request) (*model_setting.ProtocolConversionRule, error) {
	settings := model_setting.GlobalSettingsSnapshot()
	if info == nil ||
		info.ChannelMeta == nil ||
		info.RelayMode != relayconstant.RelayModeResponses ||
		settings.PassThroughRequestEnabled ||
		info.ChannelSetting.PassThroughBodyEnabled {
		return nil, nil
	}
	responsesRequest, ok := request.(*dto.OpenAIResponsesRequest)
	if !ok {
		return service.FindUnconditionalResponsesViaChatRule(
			info.ChannelId,
			info.ChannelType,
			info.OriginModelName,
		)
	}
	// FindResponsesViaChatRule deliberately skips opaque encrypted replay so the
	// normal relay can preserve it on a native Responses route. A channel test is
	// different when an explicit global rule would otherwise force a
	// Responses-to-Chat conversion: silently skipping that rule would test a
	// different wire protocol than the configured policy. Surface the same
	// safety error used by the explicit Chat mode instead.
	hasOpaqueEncryptedContent, err := relaycommon.ResponsesInputHasOpaqueEncryptedContent(responsesRequest.Input)
	if err != nil {
		return nil, err
	}
	if hasOpaqueEncryptedContent {
		if rule, err := service.FindUnconditionalResponsesViaChatRule(info.ChannelId, info.ChannelType, info.OriginModelName); err != nil {
			return nil, err
		} else if rule != nil {
			return nil, relaycommon.NewResponsesEncryptedReasoningReplayUnsupportedError(info.ChannelId)
		}
	}
	return service.FindResponsesViaChatRule(
		context.Background(),
		info.RelayMode,
		settings.PassThroughRequestEnabled,
		info.ChannelSetting,
		info.ChannelId,
		info.ChannelType,
		info.OriginModelName,
		responsesRequest,
		info.ChannelOtherSettings,
	)
}

func channelTestResponsesInput(request dto.Request) json.RawMessage {
	switch typedRequest := request.(type) {
	case *dto.OpenAIResponsesRequest:
		if typedRequest != nil {
			return typedRequest.Input
		}
	case *dto.OpenAIResponsesCompactionRequest:
		if typedRequest != nil {
			return typedRequest.Input
		}
	}
	return nil
}

func rejectChannelTestOpaqueReplayForChat(info *relaycommon.RelayInfo, request dto.Request) error {
	hasOpaqueEncryptedContent, err := relaycommon.ResponsesInputHasOpaqueEncryptedContent(channelTestResponsesInput(request))
	if err != nil {
		return err
	}
	if hasOpaqueEncryptedContent {
		channelID := 0
		if info != nil {
			channelID = info.ChannelId
		}
		return relaycommon.NewResponsesEncryptedReasoningReplayUnsupportedError(channelID)
	}
	return nil
}

func validateChannelTestOpaqueReplay(info *relaycommon.RelayInfo, request dto.Request) error {
	if info == nil || info.ChannelMeta == nil ||
		(info.RelayMode != relayconstant.RelayModeResponses && info.RelayMode != relayconstant.RelayModeResponsesCompact) {
		return nil
	}
	hasOpaqueEncryptedContent, err := relaycommon.ResponsesInputHasOpaqueEncryptedContent(channelTestResponsesInput(request))
	if err != nil || !hasOpaqueEncryptedContent {
		return err
	}
	if info.ChannelOtherSettings.ExplicitlyDisablesResponsesEncryptedReasoningReplay(info.ChannelType) ||
		(info.RelayMode == relayconstant.RelayModeResponsesCompact &&
			!relaycommon.SupportsNativeOpaqueResponsesCompact(info.ChannelType, info.ChannelOtherSettings)) {
		return relaycommon.NewResponsesEncryptedReasoningReplayUnsupportedError(info.ChannelId)
	}
	return nil
}

func channelTestResponsesChatOptionsFromRule(rule *model_setting.ProtocolConversionRule) service.ResponsesChatCompatibilityOptions {
	if rule == nil || rule.Options == nil {
		return service.ResponsesChatCompatibilityOptions{}
	}
	return service.ResponsesChatCompatibilityOptions{
		EnableCustomToolBridge: rule.Options.EnableCustomToolBridge,
	}
}

func diagnoseChannelTestError(err error, newAPIError *types.NewAPIError, summary *channelTestRuntimeSummary) *channelTestErrorDiagnosis {
	message := ""
	if err != nil {
		message = err.Error()
	} else if newAPIError != nil {
		message = newAPIError.Error()
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return nil
	}

	var errorCode types.ErrorCode
	if newAPIError != nil {
		errorCode = newAPIError.GetErrorCode()
	}
	lowerMessage := strings.ToLower(message)
	requestPath := ""
	if summary != nil {
		requestPath = strings.ToLower(summary.RequestPath + " " + summary.FinalRequestPath)
	}

	if strings.Contains(lowerMessage, "compact") || strings.Contains(requestPath, "compact") {
		if strings.Contains(lowerMessage, "no available channel") ||
			strings.Contains(lowerMessage, "model") ||
			strings.Contains(lowerMessage, "unsupported endpoint") {
			return &channelTestErrorDiagnosis{
				Category:   "compact_unavailable",
				Summary:    "上游 compact 模型或 compact 路径不可用",
				Suggestion: "如果上游只开放非 compact 模型，可在模型测试中切到 Chat Completions 路径验证，或配置模型映射到上游实际可用模型。",
			}
		}
	}

	if errorCode == types.ErrorCodeModelPriceError {
		return &channelTestErrorDiagnosis{
			Category:   "pricing",
			Summary:    "模型价格或倍率配置缺失",
			Suggestion: "请检查模型价格、分组倍率和端点价格配置后再测试。",
		}
	}
	if strings.Contains(lowerMessage, "param override") || strings.Contains(lowerMessage, "参数覆盖") {
		return &channelTestErrorDiagnosis{
			Category:   "param_override",
			Summary:    "参数覆盖规则执行失败",
			Suggestion: "请检查参数覆盖 JSON、规则模式和 pass_headers 配置。",
		}
	}
	if strings.Contains(lowerMessage, "header") || strings.Contains(lowerMessage, "请求头") {
		return &channelTestErrorDiagnosis{
			Category:   "header",
			Summary:    "请求头配置执行失败",
			Suggestion: "请检查 Header Profile、请求头名称和值格式。",
		}
	}
	if strings.Contains(lowerMessage, "502") ||
		strings.Contains(lowerMessage, "503") ||
		strings.Contains(lowerMessage, "504") ||
		strings.Contains(lowerMessage, "524") ||
		strings.Contains(lowerMessage, "bad response") {
		return &channelTestErrorDiagnosis{
			Category:   "upstream_gateway",
			Summary:    "上游网关或超时错误",
			Suggestion: "请优先确认上游站点、CDN 超时、Base URL 和代理链路是否正常。",
		}
	}

	return &channelTestErrorDiagnosis{
		Category:   "unknown",
		Summary:    "模型测试失败",
		Suggestion: "请结合最终请求路径、上游模型、请求头和参数覆盖结果继续定位。",
	}
}

func buildTestRequest(model string, endpointType string, channel *model.Channel, isStream bool, options channelTestOptions) dto.Request {
	options = normalizeChannelTestOptions(options)
	testResponsesInput := buildChannelTestResponsesInput(options.TestPrompt)

	// 根据端点类型构建不同的测试请求
	if endpointType != "" {
		switch constant.EndpointType(endpointType) {
		case constant.EndpointTypeEmbeddings:
			// 返回 EmbeddingRequest
			return &dto.EmbeddingRequest{
				Model: model,
				Input: []any{"hello world"},
			}
		case constant.EndpointTypeImageGeneration:
			// 返回 ImageRequest
			return &dto.ImageRequest{
				Model:  model,
				Prompt: options.TestPrompt,
				N:      lo.ToPtr(uint(1)),
				Size:   "1024x1024",
			}
		case constant.EndpointTypeJinaRerank:
			// 返回 RerankRequest
			return &dto.RerankRequest{
				Model:     model,
				Query:     "What is Deep Learning?",
				Documents: []any{"Deep Learning is a subset of machine learning.", "Machine learning is a field of artificial intelligence."},
				TopN:      lo.ToPtr(2),
			}
		case constant.EndpointTypeOpenAIResponse:
			// 返回 OpenAIResponsesRequest
			req := &dto.OpenAIResponsesRequest{
				Model:  model,
				Input:  testResponsesInput,
				Stream: lo.ToPtr(isStream),
			}
			if options.MaxTokens != nil {
				req.MaxOutputTokens = common.GetPointer(*options.MaxTokens)
			}
			return req
		case constant.EndpointTypeOpenAIResponseCompact:
			// 返回 OpenAIResponsesCompactionRequest
			return &dto.OpenAIResponsesCompactionRequest{
				Model: model,
				Input: testResponsesInput,
			}
		case constant.EndpointTypeAnthropic, constant.EndpointTypeGemini, constant.EndpointTypeOpenAI:
			// 返回 GeneralOpenAIRequest
			maxTokens := uint(16)
			if constant.EndpointType(endpointType) == constant.EndpointTypeGemini {
				maxTokens = 3000
			}
			req := &dto.GeneralOpenAIRequest{
				Model:  model,
				Stream: lo.ToPtr(isStream),
				Messages: []dto.Message{
					{
						Role:    "user",
						Content: options.TestPrompt,
					},
				},
			}
			if options.MaxTokens != nil {
				req.MaxTokens = common.GetPointer(*options.MaxTokens)
			} else {
				req.MaxTokens = lo.ToPtr(maxTokens)
			}
			if isStream {
				req.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
			}
			return req
		}
	}

	// 自动检测逻辑（保持原有行为）
	if strings.Contains(strings.ToLower(model), "rerank") {
		return &dto.RerankRequest{
			Model:     model,
			Query:     "What is Deep Learning?",
			Documents: []any{"Deep Learning is a subset of machine learning.", "Machine learning is a field of artificial intelligence."},
			TopN:      lo.ToPtr(2),
		}
	}

	// 先判断是否为 Embedding 模型
	if strings.Contains(strings.ToLower(model), "embedding") ||
		strings.HasPrefix(model, "m3e") ||
		strings.Contains(model, "bge-") {
		// 返回 EmbeddingRequest
		return &dto.EmbeddingRequest{
			Model: model,
			Input: []any{"hello world"},
		}
	}

	// Responses compaction models (must use /v1/responses/compact)
	if strings.HasSuffix(model, ratio_setting.CompactModelSuffix) {
		return &dto.OpenAIResponsesCompactionRequest{
			Model: model,
			Input: testResponsesInput,
		}
	}

	// Responses-only models (e.g. codex series)
	if strings.Contains(strings.ToLower(model), "codex") {
		req := &dto.OpenAIResponsesRequest{
			Model:  model,
			Input:  testResponsesInput,
			Stream: lo.ToPtr(isStream),
		}
		if options.MaxTokens != nil {
			req.MaxOutputTokens = common.GetPointer(*options.MaxTokens)
		}
		return req
	}

	// Chat/Completion 请求 - 返回 GeneralOpenAIRequest
	testRequest := &dto.GeneralOpenAIRequest{
		Model:  model,
		Stream: lo.ToPtr(isStream),
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: options.TestPrompt,
			},
		},
	}
	if isStream {
		testRequest.StreamOptions = &dto.StreamOptions{IncludeUsage: true}
	}

	if options.MaxTokens != nil {
		testRequest.MaxTokens = common.GetPointer(*options.MaxTokens)
	} else if strings.HasPrefix(model, "o") {
		testRequest.MaxCompletionTokens = lo.ToPtr(uint(16))
	} else if strings.Contains(model, "thinking") {
		if !strings.Contains(model, "claude") {
			testRequest.MaxTokens = lo.ToPtr(uint(50))
		}
	} else if strings.Contains(model, "gemini") {
		testRequest.MaxTokens = lo.ToPtr(uint(3000))
	} else {
		testRequest.MaxTokens = lo.ToPtr(uint(16))
	}

	return testRequest
}

func TestChannel(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	channel, err := model.CacheGetChannel(channelId)
	if err != nil {
		channel, err = model.GetChannelById(channelId, true)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	//defer func() {
	//	if channel.ChannelInfo.IsMultiKey {
	//		go func() { _ = channel.SaveChannelInfo() }()
	//	}
	//}()
	testModel := c.Query("model")
	endpointType := c.Query("endpoint_type")
	isStream, _ := strconv.ParseBool(c.Query("stream"))
	options := parseChannelTestOptions(c)
	testUserID, err := resolveChannelTestUserID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	tik := time.Now()
	result := testChannelWithOptionsForUser(channel, testUserID, testModel, endpointType, isStream, options)
	if result.localErr != nil {
		diagnosis := diagnoseChannelTestError(result.localErr, result.newAPIError, result.runtimeConfig)
		if result.runtimeConfig != nil {
			result.runtimeConfig.ErrorDiagnosis = diagnosis
		}
		resp := gin.H{
			"success": false,
			// localErr 可能来自 URL 解析或构造请求失败，Go 的错误文本会原样
			// 嵌入完整 URL；Vertex 的 api_key 模式与 Baidu 的 access_token
			// 都把密钥放在 URL 里，因此这里必须脱敏。同级分支用
			// newAPIError.Error()（内部已脱敏），只有这一处是裸回显。
			"message":        common.MaskSensitiveInfo(result.localErr.Error()),
			"time":           0.0,
			"runtime_config": result.runtimeConfig,
		}
		if diagnosis != nil {
			resp["diagnosis"] = diagnosis
		}
		if result.newAPIError != nil {
			resp["error_code"] = result.newAPIError.GetErrorCode()
		}
		c.JSON(http.StatusOK, resp)
		return
	}
	tok := time.Now()
	milliseconds := tok.Sub(tik).Milliseconds()
	go channel.UpdateResponseTime(milliseconds)
	consumedTime := float64(milliseconds) / 1000.0
	if result.newAPIError != nil {
		diagnosis := diagnoseChannelTestError(nil, result.newAPIError, result.runtimeConfig)
		if result.runtimeConfig != nil {
			result.runtimeConfig.ErrorDiagnosis = diagnosis
		}
		c.JSON(http.StatusOK, gin.H{
			"success":        false,
			"message":        result.newAPIError.Error(),
			"time":           consumedTime,
			"error_code":     result.newAPIError.GetErrorCode(),
			"runtime_config": result.runtimeConfig,
			"diagnosis":      diagnosis,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"message":        "",
		"time":           consumedTime,
		"runtime_config": result.runtimeConfig,
	})
}

var testAllChannelsLock sync.Mutex
var testAllChannelsRunning bool = false

// autoTestChannelInterval 把配置的巡检间隔钳到至少 1 分钟：配置允许小数
// （如 0.4 或 0），math.Round 得 0 会让 Sleep(0) 退化成背靠背全量巡检
// （每轮两次全量 DB 查询），日志与数据库被刷爆。
func autoTestChannelInterval(frequency float64) time.Duration {
	minutes := int(math.Round(frequency))
	if minutes < 1 {
		minutes = 1
	}
	return time.Duration(minutes) * time.Minute
}

func testAllChannels(notify bool) error {
	testUserID, err := resolveChannelTestUserID(nil)
	if err != nil {
		return err
	}

	testAllChannelsLock.Lock()
	if testAllChannelsRunning {
		testAllChannelsLock.Unlock()
		return errors.New("测试已在运行中")
	}
	testAllChannelsRunning = true
	testAllChannelsLock.Unlock()
	channels, getChannelErr := model.GetAllChannels(0, 0, true, false)
	if getChannelErr != nil {
		// 运行标记在查库前就置位，清理它的 defer 只在下面的 gopool 闭包里。
		// 这里直接返回会让标记永久为 true：数据库恢复后自动与手动全量测试
		// 都只会得到「测试已在运行中」，直到进程重启。
		testAllChannelsLock.Lock()
		testAllChannelsRunning = false
		testAllChannelsLock.Unlock()
		return getChannelErr
	}
	var disableThreshold = int64(common.ChannelDisableThreshold * 1000)
	if disableThreshold == 0 {
		disableThreshold = 10000000 // a impossible value
	}
	gopool.Go(func() {
		// 使用 defer 确保无论如何都会重置运行状态，防止死锁
		defer func() {
			testAllChannelsLock.Lock()
			testAllChannelsRunning = false
			testAllChannelsLock.Unlock()
		}()

		for _, channel := range channels {
			if channel.Status == common.ChannelStatusManuallyDisabled {
				continue
			}
			isChannelEnabled := channel.Status == common.ChannelStatusEnabled
			tik := time.Now()
			result := testChannelWithOptionsForUser(channel, testUserID, "", "", false, defaultChannelTestOptions())
			tok := time.Now()
			milliseconds := tok.Sub(tik).Milliseconds()

			shouldBanChannel := false
			newAPIError := result.newAPIError
			// request error disables the channel
			if newAPIError != nil {
				shouldBanChannel = service.ShouldDisableChannel(result.newAPIError)
			}

			// 当错误检查通过，才检查响应时间
			if common.AutomaticDisableChannelEnabled && !shouldBanChannel {
				if milliseconds > disableThreshold {
					err := fmt.Errorf("响应时间 %.2fs 超过阈值 %.2fs", float64(milliseconds)/1000.0, float64(disableThreshold)/1000.0)
					newAPIError = types.NewOpenAIError(err, types.ErrorCodeChannelResponseTimeExceeded, http.StatusRequestTimeout)
					shouldBanChannel = true
				}
			}

			// disable channel
			if isChannelEnabled && shouldBanChannel && channel.GetAutoBan() {
				processChannelError(result.context, result.relayInfo, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, channelKeyFromTestResult(result), channel.GetAutoBan()), newAPIError)
			}

			// enable channel
			if !isChannelEnabled && service.ShouldEnableChannel(newAPIError, channel.Status) {
				service.EnableChannel(channel.Id, channelKeyFromTestResult(result), channel.Name)
			}

			channel.UpdateResponseTime(milliseconds)
			time.Sleep(common.RequestInterval)
		}

		if notify {
			service.NotifyRootUser(dto.NotifyTypeChannelTest, "通道测试完成", "所有通道测试已完成")
		}
	})
	return nil
}

func TestAllChannels(c *gin.Context) {
	err := testAllChannels(true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

var autoTestChannelsOnce sync.Once

func AutomaticallyTestChannels() {
	// 只在Master节点定时测试渠道
	if !common.IsMasterNode {
		return
	}
	autoTestChannelsOnce.Do(func() {
		for {
			if !operation_setting.MonitorSettingSnapshot().AutoTestChannelEnabled {
				time.Sleep(1 * time.Minute)
				continue
			}
			for {
				frequency := operation_setting.MonitorSettingSnapshot().AutoTestChannelMinutes
				time.Sleep(autoTestChannelInterval(frequency))
				common.SysLog(fmt.Sprintf("automatically test channels with interval %f minutes", frequency))
				common.SysLog("automatically testing all channels")
				var testErr error
				common.RunMaintenanceTickSafely("automatic channel test", func() { testErr = testAllChannels(false) })
				if err := testErr; err != nil {
					// 调度器此前把错误整个丢掉还照打 finished：巡检停止（例如
					// 运行标记未释放）在日志里完全看不出来。
					common.SysError("automatically channel test failed: " + err.Error())
				} else {
					common.SysLog("automatically channel test finished")
				}
				if !operation_setting.MonitorSettingSnapshot().AutoTestChannelEnabled {
					break
				}
			}
		}
	})
}
