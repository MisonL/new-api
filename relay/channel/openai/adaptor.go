package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/ai360"
	"github.com/QuantumNous/new-api/relay/channel/lingyiwanwu"
	"github.com/QuantumNous/new-api/relaykit/dto"

	//"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/openrouter"
	"github.com/QuantumNous/new-api/relay/channel/xinference"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/common_handler"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
)

type Adaptor struct {
	ChannelType    int
	ResponseFormat string
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	// 使用 service.GeminiToOpenAIRequest 转换请求格式
	openaiRequest, err := service.GeminiToOpenAIRequest(request, info)
	if err != nil {
		return nil, err
	}
	return a.ConvertOpenAIRequest(c, info, openaiRequest)
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	//if !strings.Contains(request.Model, "claude") {
	//	return nil, fmt.Errorf("you are using openai channel type with path /v1/messages, only claude model supported convert, but got %s", request.Model)
	//}
	//if common.DebugEnabled {
	//	bodyBytes := []byte(common.GetJsonString(request))
	//	err := os.WriteFile(fmt.Sprintf("claude_request_%s.txt", c.GetString(common.RequestIdKey)), bodyBytes, 0644)
	//	if err != nil {
	//		println(fmt.Sprintf("failed to save request body to file: %v", err))
	//	}
	//}
	aiRequest, err := service.ClaudeToOpenAIRequest(*request, info)
	if err != nil {
		return nil, err
	}
	//if common.DebugEnabled {
	//	println(fmt.Sprintf("convert claude to openai request result: %s", common.GetJsonString(aiRequest)))
	//	// Save request body to file for debugging
	//	bodyBytes := []byte(common.GetJsonString(aiRequest))
	//	err = os.WriteFile(fmt.Sprintf("claude_to_openai_request_%s.txt", c.GetString(common.RequestIdKey)), bodyBytes, 0644)
	//	if err != nil {
	//		println(fmt.Sprintf("failed to save request body to file: %v", err))
	//	}
	//}
	if info.SupportStreamOptions && info.IsStream {
		aiRequest.StreamOptions = &dto.StreamOptions{
			IncludeUsage: true,
		}
	}
	if err := normalizeSenseNovaDeepSeekClaudeRequest(info, request, aiRequest); err != nil {
		return nil, err
	}
	return a.ConvertOpenAIRequest(c, info, aiRequest)
}

type senseNovaDeepSeekV4Variant string

const (
	senseNovaDeepSeekV4Flash senseNovaDeepSeekV4Variant = "flash"
	senseNovaDeepSeekV4Pro   senseNovaDeepSeekV4Variant = "pro"
)

func senseNovaDeepSeekV4VariantFor(info *relaycommon.RelayInfo, model string) senseNovaDeepSeekV4Variant {
	if info == nil || info.ChannelMeta == nil || !isSenseNovaBaseURL(info.ChannelBaseUrl) {
		return ""
	}
	baseModel := strings.TrimSpace(model)
	if info.UpstreamModelName != "" {
		baseModel = strings.TrimSpace(info.UpstreamModelName)
	}
	if parsedModel, _, _, ok := reasoning.ParseDeepSeekV4ThinkingSuffix(baseModel); ok {
		baseModel = parsedModel
	}
	normalized := strings.ToLower(baseModel)
	if strings.HasPrefix(normalized, "deepseek-v4-flash") {
		return senseNovaDeepSeekV4Flash
	}
	if strings.HasPrefix(normalized, "deepseek-v4-pro") {
		return senseNovaDeepSeekV4Pro
	}
	return ""
}

func isSenseNovaBaseURL(baseURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSuffix(parsed.Hostname(), "."), "token.sensenova.cn")
}

func normalizeSenseNovaDeepSeekClaudeRequest(info *relaycommon.RelayInfo, claudeRequest *dto.ClaudeRequest, request *dto.GeneralOpenAIRequest) error {
	if claudeRequest == nil || request == nil {
		return nil
	}
	variant := senseNovaDeepSeekV4VariantFor(info, request.Model)
	if variant == "" {
		return nil
	}

	effort := normalizeSenseNovaDeepSeekEffort(claudeRequest.GetEfforts(), variant)
	if claudeRequest.Thinking != nil {
		thinkingType := strings.ToLower(strings.TrimSpace(claudeRequest.Thinking.Type))
		switch thinkingType {
		case "enabled", "adaptive":
			if effort == "" {
				effort = defaultSenseNovaDeepSeekEffort(variant)
			}
		case "disabled":
			effort = "none"
		case "":
			// An omitted type leaves the provider default unchanged. If an
			// output_config effort was supplied, it still applies below.
		default:
			return fmt.Errorf("unsupported SenseNova DeepSeek thinking.type %q", claudeRequest.Thinking.Type)
		}
		if variant == senseNovaDeepSeekV4Pro && thinkingType != "" {
			thinkingJSON, err := common.Marshal(map[string]string{"type": thinkingType})
			if err != nil {
				return fmt.Errorf("marshal SenseNova DeepSeek thinking: %w", err)
			}
			request.THINKING = thinkingJSON
		} else {
			// Flash documents reasoning_effort as its wire-level switch and
			// does not document a top-level thinking object.
			request.THINKING = nil
		}
	}
	if effort != "" {
		request.ReasoningEffort = effort
	}
	return nil
}

func normalizeSenseNovaDeepSeekOpenAIRequest(info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) error {
	if request == nil {
		return nil
	}
	variant := senseNovaDeepSeekV4VariantFor(info, request.Model)
	if variant == "" {
		return nil
	}

	thinkingType, err := senseNovaDeepSeekThinkingType(request.THINKING)
	if err != nil {
		return err
	}
	effort := normalizeSenseNovaDeepSeekEffort(request.ReasoningEffort, variant)
	if thinkingType == "disabled" {
		effort = "none"
	}
	if effort == "none" && variant == senseNovaDeepSeekV4Pro {
		thinkingType = "disabled"
	}
	if effort != "" {
		request.ReasoningEffort = effort
	}
	if variant == senseNovaDeepSeekV4Flash {
		request.THINKING = nil
	} else if thinkingType != "" {
		thinkingJSON, marshalErr := common.Marshal(map[string]string{"type": thinkingType})
		if marshalErr != nil {
			return fmt.Errorf("marshal SenseNova DeepSeek thinking: %w", marshalErr)
		}
		request.THINKING = thinkingJSON
	}

	thinkingEnabled := effort != "none" && thinkingType != "disabled"
	if err := normalizeSenseNovaDeepSeekMessages(request, variant, thinkingEnabled); err != nil {
		return err
	}
	if info != nil {
		info.ReasoningEffort = request.ReasoningEffort
	}
	return nil
}

func senseNovaDeepSeekThinkingType(raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 || common.GetJsonType(raw) == "null" {
		return "", nil
	}
	var thinking dto.Thinking
	if err := common.Unmarshal(raw, &thinking); err != nil {
		return "", fmt.Errorf("invalid SenseNova DeepSeek thinking: %w", err)
	}
	typ := strings.ToLower(strings.TrimSpace(thinking.Type))
	switch typ {
	case "", "enabled", "disabled", "adaptive":
		return typ, nil
	default:
		return "", fmt.Errorf("unsupported SenseNova DeepSeek thinking.type %q", thinking.Type)
	}
}

func normalizeSenseNovaDeepSeekMessages(request *dto.GeneralOpenAIRequest, variant senseNovaDeepSeekV4Variant, thinkingEnabled bool) error {
	for messageIndex := range request.Messages {
		message := &request.Messages[messageIndex]
		if message.Role != "assistant" {
			continue
		}
		toolCalls, err := message.ParseToolCallsStrict()
		if err != nil {
			return fmt.Errorf("messages[%d]: %w", messageIndex, err)
		}
		if !thinkingEnabled {
			// 通用 Claude→OpenAI 转换会给 DeepSeek 系上游的 tool_calls 轮次补
			// 空 reasoning_content（上游 thinking 模式要求回显）。SenseNova 能
			// 真正把 disabled 传给上游，这时上游不在 thinking 模式，空串字段
			// 只是伪造的推理历史，必须清掉；客户端历史里的真实推理文本保留。
			if message.ReasoningContent != nil && *message.ReasoningContent == "" {
				message.ReasoningContent = nil
			}
			if message.ThinkingContent != nil && *message.ThinkingContent == "" {
				message.ThinkingContent = nil
			}
		}
		hasReasoning := message.ReasoningContent != nil || message.ThinkingContent != nil || message.Reasoning != nil
		reasoningText := message.GetReasoningContent()
		if variant == senseNovaDeepSeekV4Pro {
			if message.ThinkingContent == nil && hasReasoning {
				message.ThinkingContent = &reasoningText
			}
			message.ReasoningContent = nil
			message.Reasoning = nil
			if len(toolCalls) > 0 && thinkingEnabled && !hasReasoning {
				emptyThinking := ""
				message.ThinkingContent = &emptyThinking
			}
			continue
		}

		if message.ReasoningContent == nil && hasReasoning {
			message.ReasoningContent = &reasoningText
		}
		message.ThinkingContent = nil
		message.Reasoning = nil
		if len(toolCalls) > 0 && thinkingEnabled && !hasReasoning {
			emptyReasoning := ""
			message.ReasoningContent = &emptyReasoning
		}
	}
	return nil
}

func normalizeSenseNovaDeepSeekEffort(effort string, variant senseNovaDeepSeekV4Variant) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal":
		return "low"
	case "xhigh":
		return "high"
	case "max":
		if variant == senseNovaDeepSeekV4Flash {
			return "high"
		}
		return "max"
	default:
		return strings.ToLower(strings.TrimSpace(effort))
	}
}

func defaultSenseNovaDeepSeekEffort(variant senseNovaDeepSeekV4Variant) string {
	if variant == senseNovaDeepSeekV4Pro {
		return "high"
	}
	return "medium"
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType

	// initialize ThinkingContentInfo when thinking_to_content is enabled
	if info.ChannelSetting.ThinkingToContent {
		info.ThinkingContentInfo = relaycommon.ThinkingContentInfo{
			IsFirstThinkingContent:  true,
			SendLastThinkingContent: false,
			HasSentThinkingContent:  false,
		}
	}
}

func isAgnesImageModelName(model string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "agnes-image-")
}

func usesAgnesProtocol(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	if info.ChannelMeta != nil && info.ChannelMeta.ChannelType == constant.ChannelTypeAgnes {
		return true
	}
	return isAgnesImageModelName(relayInfoUpstreamModelName(info))
}

func relayInfoUpstreamModelName(info *relaycommon.RelayInfo) string {
	if info == nil || info.ChannelMeta == nil {
		return ""
	}
	return info.ChannelMeta.UpstreamModelName
}

func agnesImageInputPayload(request dto.ImageRequest) (json.RawMessage, bool, error) {
	candidates := []json.RawMessage{request.Images, request.Image}
	for _, raw := range candidates {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		switch common.GetJsonType(trimmed) {
		case "array":
			return trimmed, true, nil
		case "string":
			var single string
			if err := common.Unmarshal(trimmed, &single); err != nil {
				return nil, false, fmt.Errorf("decode Agnes image input failed: %w", err)
			}
			payload, err := common.Marshal([]string{single})
			if err != nil {
				return nil, false, fmt.Errorf("marshal Agnes image input failed: %w", err)
			}
			return payload, true, nil
		default:
			return nil, false, fmt.Errorf("unsupported Agnes image input type: %s", common.GetJsonType(trimmed))
		}
	}
	return nil, false, nil
}

func normalizeAgnesImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (dto.ImageRequest, error) {
	modelName := strings.TrimSpace(request.Model)
	if upstreamModelName := strings.TrimSpace(relayInfoUpstreamModelName(info)); upstreamModelName != "" {
		modelName = upstreamModelName
	}
	if !usesAgnesProtocol(info) && !isAgnesImageModelName(modelName) {
		return request, nil
	}

	if info != nil && info.RelayMode == relayconstant.RelayModeImagesEdits && !isJSONRequest(c) {
		return request, errors.New("Agnes image models require JSON image edit requests with public image URLs or data URI base64 inputs")
	}

	extraBody := make(map[string]json.RawMessage)
	if trimmed := bytes.TrimSpace(request.ExtraBody); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := common.Unmarshal(trimmed, &extraBody); err != nil {
			return request, fmt.Errorf("decode Agnes image extra_body failed: %w", err)
		}
	}

	inputPayload, hasInputPayload, err := agnesImageInputPayload(request)
	if err != nil {
		return request, err
	}
	if hasInputPayload {
		extraBody["image"] = inputPayload
		request.Image = nil
		request.Images = nil
	}

	switch strings.ToLower(strings.TrimSpace(request.ResponseFormat)) {
	case "url":
		rawURL, err := common.Marshal("url")
		if err != nil {
			return request, fmt.Errorf("marshal Agnes image url response_format failed: %w", err)
		}
		extraBody["response_format"] = rawURL
		request.ResponseFormat = ""
		request.ReturnBase64 = nil
	case "b64_json":
		request.ResponseFormat = ""
		if hasInputPayload || (info != nil && info.RelayMode == relayconstant.RelayModeImagesEdits) {
			rawB64, err := common.Marshal("b64_json")
			if err != nil {
				return request, fmt.Errorf("marshal Agnes image b64_json response_format failed: %w", err)
			}
			extraBody["response_format"] = rawB64
			request.ReturnBase64 = nil
		} else {
			request.ReturnBase64 = lo.ToPtr(true)
		}
	}

	if len(extraBody) > 0 {
		rawExtraBody, err := common.Marshal(extraBody)
		if err != nil {
			return request, fmt.Errorf("marshal Agnes image extra_body failed: %w", err)
		}
		request.ExtraBody = rawExtraBody
	}
	return request, nil
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	requestURLPath := info.RequestURLPath
	if info.RelayMode == relayconstant.RelayModeRealtime {
		var err error
		requestURLPath, err = rewriteRealtimeModelQuery(requestURLPath, info.UpstreamModelName)
		if err != nil {
			return "", fmt.Errorf("rewrite realtime model query: %w", err)
		}
		if strings.HasPrefix(info.ChannelBaseUrl, "https://") {
			baseUrl := strings.TrimPrefix(info.ChannelBaseUrl, "https://")
			baseUrl = "wss://" + baseUrl
			info.ChannelBaseUrl = baseUrl
		} else if strings.HasPrefix(info.ChannelBaseUrl, "http://") {
			baseUrl := strings.TrimPrefix(info.ChannelBaseUrl, "http://")
			baseUrl = "ws://" + baseUrl
			info.ChannelBaseUrl = baseUrl
		}
	}
	switch info.ChannelType {
	case constant.ChannelTypeAzure:
		apiVersion := info.ApiVersion
		if apiVersion == "" {
			apiVersion = constant.AzureDefaultAPIVersion
		}
		// https://learn.microsoft.com/en-us/azure/cognitive-services/openai/chatgpt-quickstart?pivots=rest-api&tabs=command-line#rest-api
		requestURL := strings.Split(info.RequestURLPath, "?")[0]
		requestURL = fmt.Sprintf("%s?api-version=%s", requestURL, apiVersion)
		task := strings.TrimPrefix(requestURL, "/v1/")

		if info.RelayFormat == types.RelayFormatClaude {
			task = strings.TrimPrefix(task, "messages")
			task = "chat/completions" + task
		}

		// 特殊处理 responses API（包含 compact）
		if info.RelayMode == relayconstant.RelayModeResponses || info.RelayMode == relayconstant.RelayModeResponsesCompact {
			responsesApiVersion := "preview"

			subUrl := "/openai/v1/responses"
			if strings.Contains(info.ChannelBaseUrl, "cognitiveservices.azure.com") {
				subUrl = "/openai/responses"
				responsesApiVersion = apiVersion
			}

			if info.ChannelOtherSettings.AzureResponsesVersion != "" {
				responsesApiVersion = info.ChannelOtherSettings.AzureResponsesVersion
			}

			// compact 模式追加 /compact
			if info.RelayMode == relayconstant.RelayModeResponsesCompact {
				subUrl = subUrl + "/compact"
			}

			requestURL = fmt.Sprintf("%s?api-version=%s", subUrl, responsesApiVersion)
			return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, requestURL, info.ChannelType), nil
		}

		model_ := info.UpstreamModelName
		// 2025年5月10日后创建的渠道不移除.
		if info.ChannelCreateTime < constant.AzureNoRemoveDotTime {
			model_ = strings.Replace(model_, ".", "", -1)
		}
		// https://github.com/songquanpeng/one-api/issues/67
		requestURL = fmt.Sprintf("/openai/deployments/%s/%s", model_, task)
		if info.RelayMode == relayconstant.RelayModeRealtime {
			requestURL = fmt.Sprintf("/openai/realtime?deployment=%s&api-version=%s", model_, apiVersion)
		}
		return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, requestURL, info.ChannelType), nil
	//case constant.ChannelTypeMiniMax:
	//	return minimax.GetRequestURL(info)
	case constant.ChannelTypeCustom:
		url := info.ChannelBaseUrl
		url = strings.Replace(url, "{model}", info.UpstreamModelName, -1)
		return url, nil
	default:
		if (info.RelayMode == relayconstant.RelayModeImagesGenerations || info.RelayMode == relayconstant.RelayModeImagesEdits) &&
			usesAgnesProtocol(info) {
			return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, "/v1/images/generations", info.ChannelType), nil
		}
		if relaycommon.IsSyntheticOpenAICompatibleResponsesCompact(info) {
			return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, "/v1/responses", info.ChannelType), nil
		}
		if (info.RelayFormat == types.RelayFormatClaude || info.RelayFormat == types.RelayFormatGemini) &&
			info.RelayMode != relayconstant.RelayModeResponses &&
			info.RelayMode != relayconstant.RelayModeResponsesCompact {
			return fmt.Sprintf("%s/v1/chat/completions", info.ChannelBaseUrl), nil
		}
		return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, requestURLPath, info.ChannelType), nil
	}
}

// rewriteRealtimeModelQuery keeps the client-facing websocket path intact
// while replacing only its model query parameter with the request-scoped
// upstream model. If no model parameter exists, the original path is returned
// byte-for-byte so providers that use a model encoded elsewhere are unaffected.
func rewriteRealtimeModelQuery(requestURLPath string, upstreamModel string) (string, error) {
	upstreamModel = strings.TrimSpace(upstreamModel)
	if upstreamModel == "" || !strings.Contains(requestURLPath, "?") {
		return requestURLPath, nil
	}
	parsed, err := url.Parse(requestURLPath)
	if err != nil {
		return "", err
	}
	values, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "", err
	}
	if _, exists := values["model"]; !exists {
		return requestURLPath, nil
	}
	values.Set("model", upstreamModel)
	parsed.RawQuery = values.Encode()
	return parsed.String(), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, header *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, header)
	forwardRemoteCompactionBetaFeatures(c, header, info)
	if isSyntheticRemoteResponsesCompactionFallback(c, info) {
		header.Set("Accept", "application/json")
	}
	if info.ChannelType == constant.ChannelTypeAzure {
		header.Set("api-key", info.ApiKey)
		return nil
	}
	if info.ChannelType == constant.ChannelTypeOpenAI && "" != info.Organization {
		header.Set("OpenAI-Organization", info.Organization)
	}
	// 检查 Header Override 是否已设置 Authorization，如果已设置则跳过默认设置
	// 这样可以避免在 Header Override 应用时被覆盖（虽然 Header Override 会在之后应用，但这里作为额外保护）
	hasAuthOverride := false
	if len(info.HeadersOverride) > 0 {
		for k := range info.HeadersOverride {
			if strings.EqualFold(k, "Authorization") {
				hasAuthOverride = true
				break
			}
		}
	}
	if info.RelayMode == relayconstant.RelayModeRealtime {
		swp := c.Request.Header.Get("Sec-WebSocket-Protocol")
		if swp != "" {
			items := []string{
				"realtime",
				"openai-insecure-api-key." + info.ApiKey,
				"openai-beta.realtime-v1",
			}
			header.Set("Sec-WebSocket-Protocol", strings.Join(items, ","))
			//req.Header.Set("Sec-WebSocket-Key", c.Request.Header.Get("Sec-WebSocket-Key"))
			//req.Header.Set("Sec-Websocket-Extensions", c.Request.Header.Get("Sec-Websocket-Extensions"))
			//req.Header.Set("Sec-Websocket-Version", c.Request.Header.Get("Sec-Websocket-Version"))
		} else {
			header.Set("openai-beta", "realtime=v1")
			if !hasAuthOverride {
				header.Set("Authorization", "Bearer "+info.ApiKey)
			}
		}
	} else {
		if !hasAuthOverride {
			header.Set("Authorization", "Bearer "+info.ApiKey)
		}
	}
	if info.ChannelType == constant.ChannelTypeOpenRouter {
		if header.Get("HTTP-Referer") == "" {
			header.Set("HTTP-Referer", "https://www.newapi.ai")
		}
		if header.Get("X-OpenRouter-Title") == "" {
			header.Set("X-OpenRouter-Title", "New API")
		}
	}
	return nil
}

func forwardRemoteCompactionBetaFeatures(c *gin.Context, header *http.Header, info *relaycommon.RelayInfo) {
	if c == nil || c.Request == nil || header == nil || info == nil ||
		info.RelayMode != relayconstant.RelayModeResponses || !info.IsStream {
		return
	}
	request, ok := info.Request.(*dto.OpenAIResponsesRequest)
	if !ok || request == nil || !request.HasCompactionTrigger() {
		return
	}
	values := c.Request.Header.Values("X-Codex-Beta-Features")
	if !codexBetaFeatureValuesContain(values, "remote_compaction_v2") {
		return
	}
	header.Del("X-Codex-Beta-Features")
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			header.Add("X-Codex-Beta-Features", value)
		}
	}
}

func codexBetaFeatureValuesContain(values []string, target string) bool {
	for _, value := range values {
		for _, feature := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(feature), target) {
				return true
			}
		}
	}
	return false
}

func isSyntheticRemoteResponsesCompactionFallback(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c == nil || info == nil || info.ChannelMeta == nil ||
		info.RelayMode != relayconstant.RelayModeResponses ||
		info.ChannelType != constant.ChannelTypeOpenAI ||
		!info.ChannelOtherSettings.HasSyntheticResponsesCompact() ||
		!common.GetContextKeyBool(c, constant.ContextKeyResponsesRemoteCompactSyntheticFallback) {
		return false
	}
	request, ok := info.Request.(*dto.OpenAIResponsesRequest)
	return ok && request != nil && request.HasCompactionTrigger()
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	if err := normalizeSenseNovaDeepSeekOpenAIRequest(info, request); err != nil {
		return nil, err
	}
	if info.ChannelType != constant.ChannelTypeOpenAI && info.ChannelType != constant.ChannelTypeAzure {
		request.StreamOptions = nil
	}
	if info.ChannelType == constant.ChannelTypeOpenRouter {
		if len(request.Usage) == 0 {
			request.Usage = json.RawMessage(`{"include":true}`)
		}
		// 适配 OpenRouter 的 thinking 后缀
		if !model_setting.ShouldPreserveThinkingSuffix(info.OriginModelName) &&
			!model_setting.ShouldPreserveThinkingSuffix(info.UpstreamModelName) &&
			strings.HasSuffix(info.UpstreamModelName, "-thinking") {
			info.UpstreamModelName = strings.TrimSuffix(info.UpstreamModelName, "-thinking")
			request.Model = info.UpstreamModelName
			if len(request.Reasoning) == 0 {
				reasoning := map[string]any{
					"enabled": true,
				}
				if request.ReasoningEffort != "" && request.ReasoningEffort != "none" {
					reasoning["effort"] = request.ReasoningEffort
				}
				marshal, err := common.Marshal(reasoning)
				if err != nil {
					return nil, fmt.Errorf("error marshalling reasoning: %w", err)
				}
				request.Reasoning = marshal
			}
			// 清空多余的ReasoningEffort
			request.ReasoningEffort = ""
		} else {
			if len(request.Reasoning) == 0 {
				// 适配 OpenAI 的 ReasoningEffort 格式
				if request.ReasoningEffort != "" {
					reasoning := map[string]any{
						"enabled": true,
					}
					if request.ReasoningEffort != "none" {
						reasoning["effort"] = request.ReasoningEffort
						marshal, err := common.Marshal(reasoning)
						if err != nil {
							return nil, fmt.Errorf("error marshalling reasoning: %w", err)
						}
						request.Reasoning = marshal
					}
				}
			}
			request.ReasoningEffort = ""
		}

		// https://docs.anthropic.com/en/api/openai-sdk#extended-thinking-support
		// 没有做排除3.5Haiku等，要出问题再加吧，最佳兼容性（不是
		if request.THINKING != nil && strings.HasPrefix(info.UpstreamModelName, "anthropic") {
			var thinking dto.Thinking // Claude标准Thinking格式
			if err := common.Unmarshal(request.THINKING, &thinking); err != nil {
				return nil, fmt.Errorf("error Unmarshal thinking: %w", err)
			}

			// 只有当 thinking.Type 是 "enabled" 时才处理
			if thinking.Type == "enabled" {
				// 检查 BudgetTokens 是否为 nil
				if thinking.BudgetTokens == nil {
					return nil, fmt.Errorf("BudgetTokens is nil when thinking is enabled")
				}

				reasoning := openrouter.RequestReasoning{
					Enabled:   true,
					MaxTokens: *thinking.BudgetTokens,
				}

				marshal, err := common.Marshal(reasoning)
				if err != nil {
					return nil, fmt.Errorf("error marshalling reasoning: %w", err)
				}

				request.Reasoning = marshal
			}

			// 清空 THINKING
			request.THINKING = nil
		}

	}
	if strings.HasPrefix(info.UpstreamModelName, "o") || strings.HasPrefix(info.UpstreamModelName, "gpt-5") {
		if lo.FromPtrOr(request.MaxCompletionTokens, uint(0)) == 0 && lo.FromPtrOr(request.MaxTokens, uint(0)) != 0 {
			request.MaxCompletionTokens = request.MaxTokens
			request.MaxTokens = nil
		}

		if strings.HasPrefix(info.UpstreamModelName, "o") {
			request.Temperature = nil
		}

		// gpt-5系列模型适配 归零不再支持的参数
		if strings.HasPrefix(info.UpstreamModelName, "gpt-5") {
			request.Temperature = nil
			request.TopP = nil
			request.LogProbs = nil
		}

		// 转换模型推理力度后缀
		effort, originModel := reasoning.ParseOpenAIReasoningEffortFromModelSuffix(info.UpstreamModelName)
		if effort != "" {
			request.ReasoningEffort = effort
			info.UpstreamModelName = originModel
			request.Model = originModel
		}

		info.ReasoningEffort = request.ReasoningEffort

		// o系列模型developer适配（o1-mini除外）
		if !strings.HasPrefix(info.UpstreamModelName, "o1-mini") && !strings.HasPrefix(info.UpstreamModelName, "o1-preview") {
			//修改第一个Message的内容，将system改为developer
			if len(request.Messages) > 0 && request.Messages[0].Role == "system" {
				request.Messages[0].Role = "developer"
			}
		}
	}

	return request, nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return request, nil
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	a.ResponseFormat = request.ResponseFormat
	if info.RelayMode == relayconstant.RelayModeAudioSpeech {
		jsonData, err := common.Marshal(request)
		if err != nil {
			return nil, fmt.Errorf("error marshalling object: %w", err)
		}
		return bytes.NewReader(jsonData), nil
	} else {
		var requestBody bytes.Buffer
		writer := multipart.NewWriter(&requestBody)

		writer.WriteField("model", request.Model)

		formData, err2 := common.ParseMultipartFormReusable(c)
		if err2 != nil {
			return nil, fmt.Errorf("error parsing multipart form: %w", err2)
		}
		defer formData.RemoveAll()

		// 打印类似 curl 命令格式的信息
		logger.LogDebug(c.Request.Context(), fmt.Sprintf("--form 'model=\"%s\"'", request.Model))

		// 遍历表单字段并打印输出
		for key, values := range formData.Value {
			if key == "model" {
				continue
			}
			for _, value := range values {
				writer.WriteField(key, value)
				logger.LogDebug(c.Request.Context(), fmt.Sprintf("--form '%s=\"%s\"'", key, value))
			}
		}

		// 从 formData 中获取文件
		fileHeaders := formData.File["file"]
		if len(fileHeaders) == 0 {
			return nil, errors.New("file is required")
		}

		// 使用 formData 中的第一个文件
		fileHeader := fileHeaders[0]
		logger.LogDebug(c.Request.Context(), fmt.Sprintf("--form 'file=@\"%s\"' (size: %d bytes, content-type: %s)",
			fileHeader.Filename, fileHeader.Size, fileHeader.Header.Get("Content-Type")))

		file, err := fileHeader.Open()
		if err != nil {
			return nil, fmt.Errorf("error opening audio file: %v", err)
		}
		defer file.Close()

		part, err := writer.CreateFormFile("file", fileHeader.Filename)
		if err != nil {
			return nil, errors.New("create form file failed")
		}
		if _, err := io.Copy(part, file); err != nil {
			return nil, errors.New("copy file failed")
		}

		// 关闭 multipart 编写器以设置分界线
		writer.Close()
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		logger.LogDebug(c.Request.Context(), fmt.Sprintf("--header 'Content-Type: %s'", writer.FormDataContentType()))
		return &requestBody, nil
	}
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	normalizedRequest, err := normalizeAgnesImageRequest(c, info, request)
	if err != nil {
		return nil, err
	}
	request = normalizedRequest

	switch info.RelayMode {
	case relayconstant.RelayModeImagesEdits:
		if isJSONRequest(c) {
			return request, nil
		}

		var requestBody bytes.Buffer
		writer := multipart.NewWriter(&requestBody)

		writer.WriteField("model", request.Model)
		// 使用已解析的 multipart 表单，避免重复解析
		mf := c.Request.MultipartForm
		if mf == nil {
			if _, err := c.MultipartForm(); err != nil {
				return nil, errors.New("failed to parse multipart form")
			}
			mf = c.Request.MultipartForm
		}

		// 写入所有非文件字段
		if mf != nil {
			for key, values := range mf.Value {
				if key == "model" {
					continue
				}
				for _, value := range values {
					writer.WriteField(key, value)
				}
			}
		}

		if mf != nil && mf.File != nil {
			// Check if "image" field exists in any form, including array notation
			var imageFiles []*multipart.FileHeader
			var exists bool

			// First check for standard "image" field
			if imageFiles, exists = mf.File["image"]; !exists || len(imageFiles) == 0 {
				// If not found, check for "image[]" field
				if imageFiles, exists = mf.File["image[]"]; !exists || len(imageFiles) == 0 {
					// If still not found, iterate through all fields to find any that start with "image["
					foundArrayImages := false
					for fieldName, files := range mf.File {
						if strings.HasPrefix(fieldName, "image[") && len(files) > 0 {
							foundArrayImages = true
							imageFiles = append(imageFiles, files...)
						}
					}

					// If no image fields found at all
					if !foundArrayImages && (len(imageFiles) == 0) {
						return nil, errors.New("image is required")
					}
				}
			}

			// Process all image files
			for i, fileHeader := range imageFiles {
				file, err := fileHeader.Open()
				if err != nil {
					return nil, fmt.Errorf("failed to open image file %d: %w", i, err)
				}

				// If multiple images, use image[] as the field name
				fieldName := "image"
				if len(imageFiles) > 1 {
					fieldName = "image[]"
				}

				// Determine MIME type based on file extension
				mimeType := detectImageMimeType(fileHeader.Filename)

				// Create a form file with the appropriate content type
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, common.SanitizeMultipartFilename(fileHeader.Filename)))
				h.Set("Content-Type", mimeType)

				part, err := writer.CreatePart(h)
				if err != nil {
					return nil, fmt.Errorf("create form part failed for image %d: %w", i, err)
				}

				if _, err := io.Copy(part, file); err != nil {
					return nil, fmt.Errorf("copy file failed for image %d: %w", i, err)
				}

				// 复制完立即关闭，避免在循环内使用 defer 占用资源
				_ = file.Close()
			}

			// Handle mask file if present
			if maskFiles, exists := mf.File["mask"]; exists && len(maskFiles) > 0 {
				maskFile, err := maskFiles[0].Open()
				if err != nil {
					return nil, errors.New("failed to open mask file")
				}
				// 复制完立即关闭，避免在循环内使用 defer 占用资源

				// Determine MIME type for mask file
				mimeType := detectImageMimeType(maskFiles[0].Filename)

				// Create a form file with the appropriate content type
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="mask"; filename="%s"`, common.SanitizeMultipartFilename(maskFiles[0].Filename)))
				h.Set("Content-Type", mimeType)

				maskPart, err := writer.CreatePart(h)
				if err != nil {
					return nil, errors.New("create form file failed for mask")
				}

				if _, err := io.Copy(maskPart, maskFile); err != nil {
					return nil, errors.New("copy mask file failed")
				}
				_ = maskFile.Close()
			}
		} else {
			return nil, errors.New("no multipart form data found")
		}

		// 关闭 multipart 编写器以设置分界线
		writer.Close()
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		return &requestBody, nil

	default:
		return request, nil
	}
}

// detectImageMimeType determines the MIME type based on the file extension
func detectImageMimeType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		// Try to detect from extension if possible
		if strings.HasPrefix(ext, ".jp") {
			return "image/jpeg"
		}
		// Default to png as a fallback
		return "image/png"
	}
}

func isJSONRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	return strings.HasPrefix(c.Request.Header.Get("Content-Type"), "application/json")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	// Responses-Lite requires explicit serial tool calls. Ordinary Responses
	// requests retain the client's parallel-tool preference.
	if c != nil && c.Request != nil && strings.EqualFold(strings.TrimSpace(c.Request.Header.Get("X-OpenAI-Internal-Codex-Responses-Lite")), "true") {
		request.ParallelToolCalls = common.RawMessage(`false`)
	}
	hasOpaqueEncryptedContent, err := service.ResponsesInputHasOpaqueEncryptedContent(relaycommon.GinRequestContext(c), request.Input)
	if err != nil {
		return nil, err
	}
	normalizedInput, normalizeResult, err := relaycommon.NormalizeResponsesInputItemIDs(request.Input)
	if err != nil {
		return nil, err
	}
	request.Input = normalizedInput
	if normalizeResult.RemovedCount > 0 {
		common.SetContextKey(c, constant.ContextKeyResponsesInputItemIDNormalizationRemovedCount, normalizeResult.RemovedCount)
		logger.LogInfo(c, fmt.Sprintf("responses invalid input item ids removed: count=%d model=%s", normalizeResult.RemovedCount, request.Model))
	}
	if hasOpaqueEncryptedContent {
		return request, nil
	}

	//  转换模型推理力度后缀
	effort, originModel := reasoning.ParseOpenAIReasoningEffortFromModelSuffix(request.Model)
	if effort != "" {
		if request.Reasoning == nil {
			request.Reasoning = &dto.Reasoning{
				Effort: effort,
			}
		} else {
			request.Reasoning.Effort = effort
		}
		request.Model = originModel
	}
	if info != nil && request.Reasoning != nil && request.Reasoning.Effort != "" {
		info.ReasoningEffort = request.Reasoning.Effort
	}
	request = ApplyResponsesReasoningContextCapability(c, info, request)
	stripCodexContext := relaycommon.ShouldStripCodexEncryptedContext(info)
	syntheticContinuation := false
	if relaycommon.IsOpenAICompatibleResponses(info) &&
		!relaycommon.IsSyntheticOpenAICompatibleResponsesCompact(info) {
		var err error
		syntheticContinuation, err = service.HasLocalSyntheticCompactReferenceWithContext(relaycommon.GinRequestContext(c), request)
		if err != nil {
			return nil, err
		}
		if info.RelayMode == relayconstant.RelayModeResponsesCompact {
			hasPreviousSynthetic, err := service.HasLocalSyntheticCompactPreviousResponseIDWithContext(relaycommon.GinRequestContext(c), request)
			if err != nil {
				return nil, err
			}
			if !hasPreviousSynthetic {
				syntheticContinuation = false
			}
		}
	}
	if syntheticContinuation {
		convertedRequest, applied, visibleOnly, applyInfo, err := service.ApplySyntheticCompactStateOrVisibleOnlyWithInfo(relaycommon.GinRequestContext(c), syntheticCompactScopeFromRelayInfo(info), request)
		service.SetSyntheticCompactApplyInfo(c, applyInfo)
		if err != nil {
			setResponsesPreviousIDActionForError(c, err)
			return nil, err
		}
		if visibleOnly {
			service.MarkResponsesCompactVisibleOnlyFallback(c, info, "stale_local_synthetic_state_visible_only")
		} else if applied {
			common.SetContextKey(c, constant.ContextKeyResponsesPreviousIDAction, "cleared_by_synthetic_restore")
		}
		if stripCodexContext && !relaycommon.IsSyntheticOpenAICompatibleResponsesCompact(info) {
			return stripUnsupportedResponsesInputForRequest(info, convertedRequest, stripCodexContext)
		}
		return convertedRequest, nil
	}
	if isSyntheticRemoteResponsesCompactionFallback(c, info) {
		convertedRequest, err := service.BuildSyntheticCompactSummaryRequest(relaycommon.GinRequestContext(c), syntheticCompactScopeFromRelayInfo(info), request)
		if err != nil {
			setResponsesPreviousIDActionForError(c, err)
			return nil, err
		}
		return convertedRequest, nil
	}
	if relaycommon.IsSyntheticOpenAICompatibleResponsesCompact(info) {
		requestContext := relaycommon.GinRequestContext(c)
		if shouldRejectResponsesRESTPreviousResponseID(info, request) {
			requestContext = markResponsesCompactVisibleOnlyForUpstreamProfile(c, requestContext)
		}
		convertedRequest, err := service.BuildSyntheticCompactSummaryRequest(requestContext, syntheticCompactScopeFromRelayInfo(info), request)
		if err != nil {
			setResponsesPreviousIDActionForError(c, err)
			return nil, err
		}
		return convertedRequest, nil
	}
	if shouldRejectResponsesRESTPreviousResponseID(info, request) {
		common.SetContextKey(c, constant.ContextKeyResponsesPreviousIDAction, "rejected_by_upstream_profile")
		return nil, fmt.Errorf("%w: previous_response_id is not supported by upstream profile %s over REST; use Responses WebSocket v2 or a native Responses-capable upstream", service.ErrResponsesRESTPreviousIDUnsupported, info.ChannelOtherSettings.NormalizedResponsesUpstreamProfile())
	}
	if strings.TrimSpace(request.PreviousResponseID) != "" {
		common.SetContextKey(c, constant.ContextKeyResponsesPreviousIDAction, "forwarded_upstream")
	}
	if info != nil && stripCodexContext && !relaycommon.IsSyntheticOpenAICompatibleResponsesCompact(info) {
		var err error
		request, err = stripUnsupportedResponsesInputForRequest(info, request, stripCodexContext)
		if err != nil {
			return nil, err
		}
	}
	if relaycommon.IsNativeOpenAICompatibleResponsesCompact(info) {
		return request, nil
	}
	if relaycommon.ShouldHandleSyntheticOpenAICompatibleResponses(info) {
		convertedRequest, _, applyInfo, err := service.ApplySyntheticCompactStateWithInfo(relaycommon.GinRequestContext(c), syntheticCompactScopeFromRelayInfo(info), request)
		service.SetSyntheticCompactApplyInfo(c, applyInfo)
		if err != nil {
			setResponsesPreviousIDActionForError(c, err)
		}
		return convertedRequest, err
	}
	return request, nil
}

func ApplyResponsesReasoningContextCapability(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) dto.OpenAIResponsesRequest {
	if request.Reasoning == nil || len(bytes.TrimSpace(request.Reasoning.Context)) == 0 {
		return request
	}

	decision := relaycommon.ResolveResponsesReasoningContextCapabilityDecision(info, request.Model)
	if decision.Capability == dto.ResponsesReasoningContextCapabilityUnsupported {
		strippedRequest, stripped := relaycommon.StripResponsesReasoningContext(request)
		if stripped {
			request = strippedRequest
			common.SysLog(fmt.Sprintf(
				"responses reasoning context stripped by channel capability: channel_id=%d model=%s profile=%s",
				decision.ChannelID,
				decision.Model,
				decision.Profile,
			))
		}
	}
	if c != nil {
		common.SetContextKey(c, constant.ContextKeyResponsesReasoningContextAction, decision.Action)
	}
	return request
}

func markResponsesCompactVisibleOnlyForUpstreamProfile(c *gin.Context, requestContext context.Context) context.Context {
	if requestContext == nil {
		requestContext = context.Background()
	}
	requestContext = context.WithValue(requestContext, constant.ContextKeyResponsesCompactVisibleOnly, true)
	if c != nil {
		common.SetContextKey(c, constant.ContextKeyResponsesCompactVisibleOnly, true)
		common.SetContextKey(c, constant.ContextKeyResponsesPreviousIDAction, "cleared_by_upstream_profile")
		if c.Request != nil {
			c.Request = c.Request.WithContext(requestContext)
		}
	}
	return requestContext
}

func setResponsesPreviousIDActionForError(c *gin.Context, err error) {
	if c != nil && errors.Is(err, service.ErrSyntheticCompactStateNotFound) {
		common.SetContextKey(c, constant.ContextKeyResponsesPreviousIDAction, "missing_local_synthetic_state")
	}
}

func shouldRejectResponsesRESTPreviousResponseID(info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	if !relaycommon.IsOpenAICompatibleResponses(info) ||
		!info.ChannelOtherSettings.DisallowsResponsesRESTPreviousResponseID() {
		return false
	}
	return strings.TrimSpace(request.PreviousResponseID) != ""
}

func syntheticCompactScopeFromRelayInfo(info *relaycommon.RelayInfo) service.SyntheticCompactStateScope {
	return service.SyntheticCompactScopeFromSource(info)
}

func stripUnsupportedResponsesInputForRequest(info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest, stripEncryptedReasoning bool) (dto.OpenAIResponsesRequest, error) {
	if !stripEncryptedReasoning {
		return request, nil
	}
	request, result, err := relaycommon.StripEncryptedReasoningFromResponsesRequest(request)
	if err != nil {
		return dto.OpenAIResponsesRequest{}, err
	}
	if result.RemovedCount() == 0 {
		return request, nil
	}
	channelID := 0
	originModelName := ""
	if info != nil {
		originModelName = info.OriginModelName
		if info.ChannelMeta != nil {
			channelID = info.ChannelMeta.ChannelId
		}
	}
	common.SysLog(fmt.Sprintf(
		"responses encrypted reasoning context removed for OpenAI-compatible channel: channel_id=%d model=%s encrypted_reasoning_items=%d remaining_items=%d",
		channelID,
		originModelName,
		result.EncryptedReasoningCount,
		result.RemainingCount,
	))
	return request, nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	if info.RelayMode == relayconstant.RelayModeAudioTranscription ||
		info.RelayMode == relayconstant.RelayModeAudioTranslation ||
		(info.RelayMode == relayconstant.RelayModeImagesEdits && !isJSONRequest(c)) {
		return channel.DoFormRequest(a, c, info, requestBody)
	} else if info.RelayMode == relayconstant.RelayModeRealtime {
		return channel.DoWssRequest(a, c, info, requestBody)
	} else {
		return channel.DoApiRequest(a, c, info, requestBody)
	}
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	switch info.RelayMode {
	case relayconstant.RelayModeRealtime:
		err, usage = OpenaiRealtimeHandler(c, info)
	case relayconstant.RelayModeAudioSpeech:
		usage = OpenaiTTSHandler(c, resp, info)
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err, usage = OpenaiSTTHandler(c, resp, info, a.ResponseFormat)
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		usage, err = OpenaiHandlerWithUsage(c, info, resp)
	case relayconstant.RelayModeRerank:
		usage, err = common_handler.RerankHandler(c, info, resp)
	case relayconstant.RelayModeResponses:
		if isSyntheticRemoteResponsesCompactionFallback(c, info) {
			usage, err = OaiSyntheticRemoteResponsesCompactionHandler(c, info, resp)
		} else if info.IsStream {
			usage, err = OaiResponsesStreamHandler(c, info, resp)
		} else {
			usage, err = OaiResponsesHandler(c, info, resp)
		}
	case relayconstant.RelayModeResponsesCompact:
		if relaycommon.IsSyntheticOpenAICompatibleResponsesCompact(info) {
			usage, err = OaiSyntheticResponsesCompactionHandler(c, info, resp)
		} else {
			usage, err = OaiResponsesCompactionHandler(c, info, resp)
		}
	default:
		if info.IsStream {
			usage, err = OaiStreamHandler(c, info, resp)
		} else {
			usage, err = OpenaiHandler(c, info, resp)
		}
	}
	return
}

func (a *Adaptor) GetModelList() []string {
	switch a.ChannelType {
	case constant.ChannelTypeAgnes:
		return AgnesModelList
	case constant.ChannelType360:
		return ai360.ModelList
	case constant.ChannelTypeLingYiWanWu:
		return lingyiwanwu.ModelList
	//case constant.ChannelTypeMiniMax:
	//	return minimax.ModelList
	case constant.ChannelTypeXinference:
		return xinference.ModelList
	case constant.ChannelTypeOpenRouter:
		return openrouter.ModelList
	default:
		return ModelList
	}
}

func (a *Adaptor) GetChannelName() string {
	switch a.ChannelType {
	case constant.ChannelTypeAgnes:
		return AgnesChannelName
	case constant.ChannelType360:
		return ai360.ChannelName
	case constant.ChannelTypeLingYiWanWu:
		return lingyiwanwu.ChannelName
	//case constant.ChannelTypeMiniMax:
	//	return minimax.ChannelName
	case constant.ChannelTypeXinference:
		return xinference.ChannelName
	case constant.ChannelTypeOpenRouter:
		return openrouter.ChannelName
	default:
		return ChannelName
	}
}
