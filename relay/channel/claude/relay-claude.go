package claude

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/reasonmap"
	"github.com/QuantumNous/new-api/relaykit/dto"
	relayconvert "github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func stopReasonClaude2OpenAI(reason string) string {
	return reasonmap.ClaudeStopReasonToOpenAIFinishReason(reason)
}

// stopReasonClaude2OpenAIStrict 的实现已迁到 service/finish_reason_strict.go
// （处置清单第 17 项：反方向共享助手；批 3 裁定 9.2.2 a–e 全部保留本地语义）。
// 本文件内部需要它的两个调用点（下面的 HandleStreamResponseData 与
// HandleClaudeResponseData）改调 service.StopReasonClaude2OpenAIStrict。

func maybeMarkClaudeRefusal(c *gin.Context, stopReason string) {
	if c == nil {
		return
	}
	if strings.EqualFold(stopReason, "refusal") {
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "claude_stop_reason=refusal")
	}
}

func StreamResponseClaude2OpenAI(claudeResponse *dto.ClaudeResponse) *dto.ChatCompletionsStreamResponse {
	return relayconvert.StreamResponseClaude2OpenAI(claudeResponse)
}

func ResponseClaude2OpenAI(claudeResponse *dto.ClaudeResponse) *dto.OpenAITextResponse {
	return relayconvert.ResponseClaude2OpenAI(claudeResponse)
}

type ClaudeResponseInfo struct {
	ResponseId   string
	Created      int64
	Model        string
	ResponseText strings.Builder
	Usage        *dto.Usage
	Done         bool
	// SawMessageStop 记录上游发来过协议终止事件 message_stop。Anthropic 不发送
	// OpenAI 风格的 `data: [DONE]`，扫描器在干净 EOF 时若未见 [DONE] 会把流判成
	// 上游中断；处理器见到 message_stop 时据此标记正常结束。
	SawMessageStop bool
}

func cacheCreationTokensForOpenAIUsage(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	splitCacheCreationTokens := usage.ClaudeCacheCreation5mTokens + usage.ClaudeCacheCreation1hTokens
	if splitCacheCreationTokens == 0 {
		return usage.PromptTokensDetails.CachedCreationTokens
	}
	if usage.PromptTokensDetails.CachedCreationTokens > splitCacheCreationTokens {
		return usage.PromptTokensDetails.CachedCreationTokens
	}
	return splitCacheCreationTokens
}

// inputTokensForClaudePatch keeps native Anthropic usage untouched. Only an
// OpenAI-semantic usage carries a prompt total that includes cached tokens;
// converting it for an Anthropic message_delta must subtract them.
func inputTokensForClaudePatch(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.UsageSemantic != "openai" {
		return usage.PromptTokens
	}
	inputTokens := usage.PromptTokens -
		usage.PromptTokensDetails.CachedTokens -
		usage.PromptTokensDetails.CachedCreationTokens
	if inputTokens < 0 {
		return 0
	}
	return inputTokens
}

func buildOpenAIStyleUsageFromClaudeUsage(usage *dto.Usage) dto.Usage {
	if usage == nil {
		return dto.Usage{}
	}
	clone := *usage
	clone.ClaudeCacheCreation5mTokens, clone.ClaudeCacheCreation1hTokens = service.NormalizeCacheCreationSplit(
		usage.PromptTokensDetails.CachedCreationTokens,
		usage.ClaudeCacheCreation5mTokens,
		usage.ClaudeCacheCreation1hTokens,
	)
	cacheCreationTokens := cacheCreationTokensForOpenAIUsage(usage)
	totalInputTokens := usage.PromptTokens + usage.PromptTokensDetails.CachedTokens + cacheCreationTokens
	clone.PromptTokens = totalInputTokens
	clone.InputTokens = totalInputTokens
	clone.TotalTokens = totalInputTokens + usage.CompletionTokens
	clone.UsageSemantic = "openai"
	clone.UsageSource = "anthropic"
	return clone
}

func buildMessageDeltaPatchUsage(claudeResponse *dto.ClaudeResponse, claudeInfo *ClaudeResponseInfo) *dto.ClaudeUsage {
	usage := &dto.ClaudeUsage{}
	if claudeResponse != nil && claudeResponse.Usage != nil {
		*usage = *claudeResponse.Usage
	}

	if claudeInfo == nil || claudeInfo.Usage == nil {
		return usage
	}

	if usage.InputTokens == 0 && claudeInfo.Usage.PromptTokens > 0 {
		usage.InputTokens = inputTokensForClaudePatch(claudeInfo.Usage)
	}
	if usage.CacheReadInputTokens == 0 && claudeInfo.Usage.PromptTokensDetails.CachedTokens > 0 {
		usage.CacheReadInputTokens = claudeInfo.Usage.PromptTokensDetails.CachedTokens
	}
	if usage.CacheCreationInputTokens == 0 && claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens > 0 {
		usage.CacheCreationInputTokens = claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens
	}
	cacheCreation5m := 0
	cacheCreation1h := 0
	if usage.CacheCreation != nil {
		cacheCreation5m = usage.CacheCreation.Ephemeral5mInputTokens
		cacheCreation1h = usage.CacheCreation.Ephemeral1hInputTokens
	} else {
		cacheCreation5m = claudeInfo.Usage.ClaudeCacheCreation5mTokens
		cacheCreation1h = claudeInfo.Usage.ClaudeCacheCreation1hTokens
	}
	cacheCreation5m, cacheCreation1h = service.NormalizeCacheCreationSplit(
		usage.CacheCreationInputTokens,
		cacheCreation5m,
		cacheCreation1h,
	)
	if usage.CacheCreation == nil && (cacheCreation5m > 0 || cacheCreation1h > 0) {
		usage.CacheCreation = &dto.ClaudeCacheCreationUsage{}
	}
	if usage.CacheCreation != nil {
		usage.CacheCreation.Ephemeral5mInputTokens = cacheCreation5m
		usage.CacheCreation.Ephemeral1hInputTokens = cacheCreation1h
	}
	return usage
}

func shouldSkipClaudeMessageDeltaUsagePatch(info *relaycommon.RelayInfo) bool {
	if model_setting.GlobalSettingsSnapshot().PassThroughRequestEnabled {
		return true
	}
	if info == nil {
		return false
	}
	return info.ChannelSetting.PassThroughBodyEnabled
}

func patchClaudeMessageDeltaUsageData(data string, usage *dto.ClaudeUsage) string {
	if data == "" || usage == nil {
		return data
	}

	data = setMessageDeltaUsageInt(data, "usage.input_tokens", usage.InputTokens)
	data = setMessageDeltaUsageInt(data, "usage.cache_read_input_tokens", usage.CacheReadInputTokens)
	data = setMessageDeltaUsageInt(data, "usage.cache_creation_input_tokens", usage.CacheCreationInputTokens)

	if usage.CacheCreation != nil {
		data = setMessageDeltaUsageInt(data, "usage.cache_creation.ephemeral_5m_input_tokens", usage.CacheCreation.Ephemeral5mInputTokens)
		data = setMessageDeltaUsageInt(data, "usage.cache_creation.ephemeral_1h_input_tokens", usage.CacheCreation.Ephemeral1hInputTokens)
	}

	return data
}

func setMessageDeltaUsageInt(data string, path string, localValue int) string {
	if localValue <= 0 {
		return data
	}

	upstreamValue := gjson.Get(data, path)
	if upstreamValue.Exists() && upstreamValue.Int() > 0 {
		return data
	}

	patchedData, err := sjson.Set(data, path, localValue)
	if err != nil {
		return data
	}
	return patchedData
}

func FormatClaudeResponseInfo(claudeResponse *dto.ClaudeResponse, oaiResponse *dto.ChatCompletionsStreamResponse, claudeInfo *ClaudeResponseInfo) bool {
	if claudeInfo == nil {
		return false
	}
	if claudeInfo.Usage == nil {
		claudeInfo.Usage = &dto.Usage{}
	}
	if claudeResponse.Type == "message_start" {
		if claudeResponse.Message != nil {
			claudeInfo.ResponseId = claudeResponse.Message.Id
			claudeInfo.Model = claudeResponse.Message.Model
		}

		// message_start, 获取usage
		if claudeResponse.Message != nil && claudeResponse.Message.Usage != nil {
			claudeInfo.Usage.PromptTokens = claudeResponse.Message.Usage.InputTokens
			claudeInfo.Usage.UsageSemantic = "anthropic"
			claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Message.Usage.CacheReadInputTokens
			claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Message.Usage.CacheCreationInputTokens
			claudeInfo.Usage.ClaudeCacheCreation5mTokens = claudeResponse.Message.Usage.GetCacheCreation5mTokens()
			claudeInfo.Usage.ClaudeCacheCreation1hTokens = claudeResponse.Message.Usage.GetCacheCreation1hTokens()
			claudeInfo.Usage.CompletionTokens = claudeResponse.Message.Usage.OutputTokens
		}
	} else if claudeResponse.Type == "content_block_delta" {
		if claudeResponse.Delta != nil {
			if claudeResponse.Delta.Text != nil {
				claudeInfo.ResponseText.WriteString(*claudeResponse.Delta.Text)
			}
			if claudeResponse.Delta.Thinking != nil {
				claudeInfo.ResponseText.WriteString(*claudeResponse.Delta.Thinking)
			}
		}
	} else if claudeResponse.Type == "message_delta" {
		// 最终的usage获取
		if claudeResponse.Usage != nil {
			claudeInfo.Usage.UsageSemantic = "anthropic"
			if claudeResponse.Usage.InputTokens > 0 {
				// 不叠加，只取最新的
				claudeInfo.Usage.PromptTokens = claudeResponse.Usage.InputTokens
			}
			if claudeResponse.Usage.CacheReadInputTokens > 0 {
				claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Usage.CacheReadInputTokens
			}
			if claudeResponse.Usage.CacheCreationInputTokens > 0 {
				claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Usage.CacheCreationInputTokens
			}
			if cacheCreation5m := claudeResponse.Usage.GetCacheCreation5mTokens(); cacheCreation5m > 0 {
				claudeInfo.Usage.ClaudeCacheCreation5mTokens = cacheCreation5m
			}
			if cacheCreation1h := claudeResponse.Usage.GetCacheCreation1hTokens(); cacheCreation1h > 0 {
				claudeInfo.Usage.ClaudeCacheCreation1hTokens = cacheCreation1h
			}
			if claudeResponse.Usage.OutputTokens > 0 {
				claudeInfo.Usage.CompletionTokens = claudeResponse.Usage.OutputTokens
			}
			claudeInfo.Usage.TotalTokens = claudeInfo.Usage.PromptTokens + claudeInfo.Usage.CompletionTokens
		}

		// 判断是否完整
		claudeInfo.Done = true
	} else if claudeResponse.Type == "content_block_start" {
	} else {
		return false
	}
	if oaiResponse != nil {
		oaiResponse.Id = claudeInfo.ResponseId
		oaiResponse.Created = claudeInfo.Created
		oaiResponse.Model = claudeInfo.Model
	}
	return true
}

// claudeStreamWebSearchRequests 从流式事件里取 server_tool_use.web_search_requests。
// Anthropic 流式在 message_delta.usage 上报；部分上游在 message_start 的
// message.usage 也携带。取两者较大值，与「不叠加、只取最新」的 usage 口径
// 一致；没有该字段时返回 0（不写 context key）。
func claudeStreamWebSearchRequests(claudeResponse *dto.ClaudeResponse) int {
	if claudeResponse == nil {
		return 0
	}
	requests := 0
	if claudeResponse.Usage != nil && claudeResponse.Usage.ServerToolUse != nil {
		requests = claudeResponse.Usage.ServerToolUse.WebSearchRequests
	}
	if claudeResponse.Message != nil && claudeResponse.Message.Usage != nil && claudeResponse.Message.Usage.ServerToolUse != nil {
		if value := claudeResponse.Message.Usage.ServerToolUse.WebSearchRequests; value > requests {
			requests = value
		}
	}
	return requests
}

func HandleStreamResponseData(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, data string) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	err := common.UnmarshalJsonStr(data, &claudeResponse)
	if err != nil {
		common.SysLog("error unmarshalling stream response: " + err.Error())
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.HasContent() {
		return types.WithClaudeError(*claudeError, http.StatusInternalServerError)
	}
	// 流式 server_tool_use.web_search_requests 必须在两条格式分支之前消费：
	// Anthropic 与 AWS Bedrock 流式都在 message_delta 的 usage 上报，Claude
	// 透传与 OpenAI 转换两条路径共用本函数，计费在
	// service.calculateTextToolCallSurcharge 里读这个 context key。缺了这段，
	// 流式请求的 web search 工具费会整笔漏记（非流式在
	// HandleClaudeResponseData 里单独写入）。
	if webSearchRequests := claudeStreamWebSearchRequests(&claudeResponse); webSearchRequests > 0 {
		c.Set("claude_web_search_requests", webSearchRequests)
	}
	if claudeResponse.Type == "message_stop" {
		claudeInfo.SawMessageStop = true
	}
	if claudeResponse.StopReason != "" {
		maybeMarkClaudeRefusal(c, claudeResponse.StopReason)
	}
	if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
		maybeMarkClaudeRefusal(c, *claudeResponse.Delta.StopReason)
	}
	if info.RelayFormat == types.RelayFormatClaude {
		FormatClaudeResponseInfo(&claudeResponse, nil, claudeInfo)

		if claudeResponse.Type == "message_start" {
			// message_start, 获取usage
			if claudeResponse.Message != nil {
				info.UpstreamModelName = claudeResponse.Message.Model
			}
			if common.GetContextKeyBool(c, constant.ContextKeyClaudeStreamPreludeSent) {
				// 重试尝试：客户端已经收到上一次尝试的 message_start。
				// 再发一次会让 Anthropic SDK 重建消息状态，这里只保留
				// usage 解析，不重复转发。
				return nil
			}
			common.SetContextKey(c, constant.ContextKeyClaudeStreamPreludeSent, true)
			// 只有生命周期帧时，中断仍可安全换渠道重试；首个内容帧到达
			// 后由下面的分支清掉这个标记。
			common.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, true)
		} else if claudeResponse.Type == "content_block_start" || claudeResponse.Type == "content_block_delta" {
			// 内容已下发，重放会重复内容，不能再重试。
			common.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, false)
		} else if claudeResponse.Type == "message_delta" {
			// 确保 message_delta 的 usage 包含完整的 input_tokens 和 cache 相关字段
			// 解决 AWS Bedrock 等上游返回的 message_delta 缺少这些字段的问题
			if !shouldSkipClaudeMessageDeltaUsagePatch(info) {
				data = patchClaudeMessageDeltaUsageData(data, buildMessageDeltaPatchUsage(&claudeResponse, claudeInfo))
			}
		}
		helper.ClaudeChunkData(c, claudeResponse, data)
	} else if info.RelayFormat == types.RelayFormatOpenAI {
		// D3（§7.1）：去掉本地 WithState 状态机，改走上游形态的 per-attempt
		// ClaudeToChatStreamState + ConvertChunk（宿主自带 server_tool_use /
		// web_search_tool_result / mcp / code_execution / web_fetch 六类块，
		// 覆盖本地原两类的全部语义）。
		state, stateErr := claudeToChatStreamState(info)
		if stateErr != nil {
			return types.NewOpenAIError(stateErr, types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
		}
		// 9.2.1 第 1/4 条（裁定=保留本地严格性）：relaykit 的 ConvertChunk 对
		// 未知事件 type 静默丢弃、对缺 id/name 的 tool_use 块产出空 tool_call，
		// 这里在交给它之前恢复为显式报错（fail-closed）。
		if validateErr := validateClaudeStreamEventForOpenAI(&claudeResponse); validateErr != nil {
			return types.NewOpenAIError(validateErr, types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
		}
		// 处置清单第 17 项：stop_reason 在交给 relaykit 之前按本地严格语义
		// 校验并归一（9.2.2 的 a–e），归一作用于转换副本、不改动原响应。
		conversionResponse, normalizeErr := withNormalizedClaudeStreamStopReason(&claudeResponse)
		if normalizeErr != nil {
			return types.NewOpenAIError(normalizeErr, types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
		}
		response, conversionErr := state.ConvertChunk(conversionResponse)
		if conversionErr != nil {
			return types.NewOpenAIError(conversionErr, types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
		}

		if !FormatClaudeResponseInfo(&claudeResponse, response, claudeInfo) {
			return nil
		}

		// 与 RelayFormatClaude 分支同样的 prelude 判定：Claude 渠道也会服务
		// OpenAI 格式客户端，缺了这段，上游只发 message_start 后断流会被当成
		// 「内容已提交」，既不换渠道重试，又按 prompt token 计费，客户端拿到空回复。
		if claudeResponse.Type == "message_start" {
			if common.GetContextKeyBool(c, constant.ContextKeyClaudeStreamPreludeSent) {
				// 重试尝试：角色帧已下发过，不重复转发；usage 解析已在上面完成。
				return nil
			}
			common.SetContextKey(c, constant.ContextKeyClaudeStreamPreludeSent, true)
			common.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, true)
		} else if claudeResponse.Type == "content_block_start" || claudeResponse.Type == "content_block_delta" {
			common.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, false)
		}

		if response != nil {
			err = helper.ObjectData(c, response)
			if err != nil {
				logger.LogError(c, "send_stream_response_failed: "+err.Error())
			}
		}
	}
	return nil
}

// validateClaudeStreamEventForOpenAI 是 9.2.1 全部裁定的宿主前置校验
// （裁定=保留本地严格性）：relaykit 的 ConvertChunk 对未知事件/未知块/未知
// delta 静默丢弃、对缺 id/name 的 tool_use 块产出空 tool_call、对缺
// partial_json 的 input_json_delta 返回 error 但状态机外无统一报错。这里在
// 交给 ConvertChunk 之前恢复本地严格分支（覆盖条件 1–9）：
//   - 事件 type 白名单（#1）；
//   - content_block_start：缺 content_block（#6）、未知块类型（#2）、
//     redacted_thinking（#8）、tool_use 缺 id/name（#4）；
//   - content_block_delta：缺 delta、未知 delta 类型（#3）、text_delta 缺
//     text（#7）、input_json_delta 缺 partial_json（#5）。
//
// hosted 工具块（server_tool_use 等 6 类）合法放行，由状态机按索引跳过。
func validateClaudeStreamEventForOpenAI(claudeResponse *dto.ClaudeResponse) error {
	if claudeResponse == nil {
		return errors.New("Claude stream response is nil")
	}
	switch claudeResponse.Type {
	case "message_start", "message_delta", "message_stop", "content_block_stop", "ping":
		return nil
	case "content_block_start":
		if claudeResponse.ContentBlock == nil {
			return errors.New("Claude content_block_start is missing content_block")
		}
		switch claudeResponse.ContentBlock.Type {
		case "text", "thinking":
			return nil
		case "tool_use":
			if strings.TrimSpace(claudeResponse.ContentBlock.Id) == "" ||
				strings.TrimSpace(claudeResponse.ContentBlock.Name) == "" {
				return errors.New("Claude tool_use content block requires id and name")
			}
			return nil
		case "redacted_thinking":
			return errors.New("Claude redacted_thinking cannot be represented as OpenAI reasoning_content")
		case "server_tool_use", "mcp_tool_use", "web_search_tool_result", "mcp_tool_result",
			"code_execution_tool_result", "web_fetch_tool_result":
			return nil
		default:
			return fmt.Errorf("Claude content block type %q is not supported by OpenAI Chat Completions", claudeResponse.ContentBlock.Type)
		}
	case "content_block_delta":
		if claudeResponse.Delta == nil {
			return errors.New("Claude content_block_delta is missing delta")
		}
		switch claudeResponse.Delta.Type {
		case "thinking_delta", "signature_delta", "citations_delta":
			return nil
		case "text_delta":
			if claudeResponse.Delta.Text == nil {
				return errors.New("Claude text_delta is missing text")
			}
			return nil
		case "input_json_delta":
			if claudeResponse.Delta.PartialJson == nil {
				return errors.New("Claude input_json_delta is missing partial_json")
			}
			return nil
		default:
			return fmt.Errorf("Claude delta type %q is not supported by OpenAI Chat Completions", claudeResponse.Delta.Type)
		}
	default:
		return fmt.Errorf("Claude stream event type %q is not supported by OpenAI Chat Completions", claudeResponse.Type)
	}
}

// validateClaudeResponseForOpenAI 是 9.2.1 非流式同族的宿主前置校验
// （裁定=保留本地严格性）：relaykit 的 ResponseClaude2OpenAI 对 tool_use 缺
// id/name、redacted_thinking 与未知块类型全部静默跳过或降级。
func ValidateClaudeResponseForOpenAI(claudeResponse *dto.ClaudeResponse) error {
	if claudeResponse == nil {
		return errors.New("Claude response is nil")
	}
	hosted := map[string]bool{
		"server_tool_use": true, "mcp_tool_use": true, "web_search_tool_result": true,
		"mcp_tool_result": true, "code_execution_tool_result": true, "web_fetch_tool_result": true,
	}
	for index, block := range claudeResponse.Content {
		switch block.Type {
		case "text", "thinking":
			continue
		case "tool_use":
			if strings.TrimSpace(block.Id) == "" || strings.TrimSpace(block.Name) == "" {
				return fmt.Errorf("Claude content[%d] tool_use requires id and name", index)
			}
			// 基线语义：工具参数必须是 JSON 对象；非对象输入无法安全表示为
			// OpenAI function.arguments，显式报错比静默下发畸形参数好。
			if block.Input != nil {
				encoded, err := common.Marshal(block.Input)
				if err != nil {
					return fmt.Errorf("Claude content[%d] tool_use input: %w", index, err)
				}
				if common.GetJsonType(encoded) != "object" {
					return fmt.Errorf("Claude content[%d] tool_use input must be a JSON object", index)
				}
			}
		case "redacted_thinking":
			return fmt.Errorf("Claude content[%d] redacted_thinking cannot be represented as OpenAI reasoning_content", index)
		default:
			if hosted[block.Type] {
				continue
			}
			return fmt.Errorf("Claude content[%d] type %q is not supported by OpenAI Chat Completions", index, block.Type)
		}
	}
	return nil
}

// claudeToChatStreamState 取或创建 per-attempt 的 Claude→Chat 流式状态机
// （照抄上游 relay/channel/claude/relay-claude.go）。InitChannelMeta 会把
// info.ClaudeToChatStreamState 置 nil，换渠道重试不会续用脏状态。
func claudeToChatStreamState(info *relaycommon.RelayInfo) (*relayconvert.ClaudeToChatStreamState, error) {
	if info != nil && info.ClaudeToChatStreamState != nil {
		state, ok := info.ClaudeToChatStreamState.(*relayconvert.ClaudeToChatStreamState)
		if !ok || state == nil {
			return nil, fmt.Errorf("invalid Claude-to-Chat stream state %T", info.ClaudeToChatStreamState)
		}
		return state, nil
	}

	state := relayconvert.NewClaudeToChatStreamState()
	if info != nil {
		info.ClaudeToChatStreamState = state
	}
	return state, nil
}

// withNormalizedClaudeStreamStopReason 返回一份浅拷贝：message_delta 的
// Delta.StopReason 经 service.NormalizeClaudeStopReasonForOpenAI 校验并归一，
// 原响应保持不动（maybeMarkClaudeRefusal 等宿主逻辑看到的仍是上游原值）。
func withNormalizedClaudeStreamStopReason(claudeResponse *dto.ClaudeResponse) (*dto.ClaudeResponse, error) {
	if claudeResponse == nil || claudeResponse.Delta == nil || claudeResponse.Delta.StopReason == nil {
		return claudeResponse, nil
	}
	normalized, err := service.NormalizeClaudeStopReasonForOpenAI(*claudeResponse.Delta.StopReason)
	if err != nil {
		return nil, err
	}
	clone := *claudeResponse
	delta := *claudeResponse.Delta
	delta.StopReason = &normalized
	clone.Delta = &delta
	return &clone, nil
}

// withNormalizedClaudeStopReason 是流式版本的兄弟助手，用于非流式响应：
// StopReason 经 service.NormalizeClaudeStopReasonForOpenAI 校验并归一，
// 返回浅拷贝，原响应保持不动。
func withNormalizedClaudeStopReason(claudeResponse *dto.ClaudeResponse) (*dto.ClaudeResponse, error) {
	if claudeResponse == nil {
		return claudeResponse, nil
	}
	// 空 stop_reason 也走归一：本地严格语义是 "" -> stop，relaykit 的
	// reasonmap 对空串原样透传（omitempty 后整字段消失）。

	normalized, err := service.NormalizeClaudeStopReasonForOpenAI(claudeResponse.StopReason)
	if err != nil {
		return nil, err
	}
	clone := *claudeResponse
	clone.StopReason = normalized
	return &clone, nil
}

func HandleStreamFinalResponse(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo) {
	// Claude 的 input_tokens 不含 cache 读/写，全缓存 prompt 的输入是显式 0；
	// 只有 input 与 cache 全为 0 才算输入缺失。输出同理：仅在确实流出了内容
	// 而 token 计数为 0 时才回填估算，拒答等无输出的显式 0 保持原值。
	missingInputUsage := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage).PromptTokens == 0
	missingOutputUsage := claudeInfo.Usage.CompletionTokens == 0 && claudeInfo.ResponseText.Len() > 0
	if missingInputUsage || missingOutputUsage || !claudeInfo.Done {
		if common.DebugEnabled {
			common.SysLog("claude response usage is not complete, maybe upstream error")
		}
		// 只补缺失字段，不整份覆盖，保留 message_start 已拿到的 cache 字段
		fallback := service.ResponseText2Usage(c, claudeInfo.ResponseText.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
		if missingOutputUsage ||
			(!claudeInfo.Done && fallback.CompletionTokens > claudeInfo.Usage.CompletionTokens) {
			claudeInfo.Usage.CompletionTokens = fallback.CompletionTokens
		}
		if missingInputUsage {
			claudeInfo.Usage.PromptTokens = fallback.PromptTokens
		}
		claudeInfo.Usage.TotalTokens = claudeInfo.Usage.PromptTokens + claudeInfo.Usage.CompletionTokens
	}
	if claudeInfo.Usage != nil {
		claudeInfo.Usage.UsageSemantic = "anthropic"
	}

	if info.RelayFormat == types.RelayFormatClaude {
		//
	} else if info.RelayFormat == types.RelayFormatOpenAI {
		if info.ShouldIncludeUsage {
			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
			response := helper.GenerateFinalUsageResponse(claudeInfo.ResponseId, claudeInfo.Created, info.UpstreamModelName, openAIUsage)
			err := helper.ObjectData(c, response)
			if err != nil {
				common.SysLog("send final response failed: " + err.Error())
			}
		}
		helper.Done(c)
	}
}

func ClaudeStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	var err *types.NewAPIError
	// 与其它渠道一致，入口先认为「尚未提交内容」：客户端此时最多只收到 ping，
	// 上游在首个数据帧前断流仍可安全换渠道。首个 message_start / 内容帧到达后
	// 由 HandleStreamResponseData 细化。缺了这行，ping 先写出会让 Written() 为真
	// 而标记为假，一次本可重试的中断会被挡成 502。
	common.SetContextKey(c, constant.ContextKeyResponsesStreamPreludeRetrySafe, true)
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		err = HandleStreamResponseData(c, info, claudeInfo, data)
		if err != nil {
			sr.Stop(err)
			return
		}
		if claudeInfo.SawMessageStop {
			// message_stop 是 Anthropic 协议的最后一个事件，与 OpenAI 的
			// [DONE] 等价：标记正常结束并停止扫描，避免扫描器的 EOF 兜底
			// 把健康流判成 upstream_transport_interrupted。
			sr.Done()
		}
	})
	if err != nil {
		// 已观测的 usage 必须随错误上抛：外层按它结算，nil 会让整笔预扣
		// 全额退还，上游已消耗的 tokens 由平台承担。OpenAI/Gemini 路径
		// 同样用 ObservedUsageOrNil。
		return relaycommon.ObservedUsageOrNil(claudeInfo.Usage), err
	}

	// 上游在首个内容帧之前断流（GOAWAY / unexpected EOF）时，此前只会
	// 静默补一个 message_stop，客户端拿到空回复却按成功计费。这里按完整版
	// 判定：首帧前可安全换渠道重放；内容已下发后的中断（含空闲超时、扫描
	// 错误）返回不可重试 502，不能补 message_stop 伪装成功。
	if newAPIError := relaycommon.UpstreamStreamInterruptedError(c, info); newAPIError != nil {
		return nil, newAPIError
	}

	HandleStreamFinalResponse(c, info, claudeInfo)
	return claudeInfo.Usage, nil
}

func HandleClaudeResponseData(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, httpResp *http.Response, data []byte) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	err := common.Unmarshal(data, &claudeResponse)
	if err != nil {
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.HasContent() {
		return types.WithClaudeError(*claudeError, http.StatusInternalServerError)
	}
	maybeMarkClaudeRefusal(c, claudeResponse.StopReason)
	if claudeInfo.Usage == nil {
		claudeInfo.Usage = &dto.Usage{}
	}
	if claudeResponse.Usage != nil {
		claudeInfo.Usage.PromptTokens = claudeResponse.Usage.InputTokens
		claudeInfo.Usage.CompletionTokens = claudeResponse.Usage.OutputTokens
		claudeInfo.Usage.TotalTokens = claudeResponse.Usage.InputTokens + claudeResponse.Usage.OutputTokens
		claudeInfo.Usage.UsageSemantic = "anthropic"
		claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Usage.CacheReadInputTokens
		claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Usage.CacheCreationInputTokens
		claudeInfo.Usage.ClaudeCacheCreation5mTokens = claudeResponse.Usage.GetCacheCreation5mTokens()
		claudeInfo.Usage.ClaudeCacheCreation1hTokens = claudeResponse.Usage.GetCacheCreation1hTokens()
	}
	var responseData []byte
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		// 处置清单第 17 项：非流式 stop_reason 同样先按本地严格语义校验并
		// 归一，再交给 relaykit；归一作用于副本，原响应保持不动。
		conversionResponse, normalizeErr := withNormalizedClaudeStopReason(&claudeResponse)
		if normalizeErr != nil {
			return types.NewOpenAIError(normalizeErr, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
		if validateErr := ValidateClaudeResponseForOpenAI(conversionResponse); validateErr != nil {
			return types.NewOpenAIError(validateErr, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}
		openaiResponse := relayconvert.ResponseClaude2OpenAI(conversionResponse)
		openaiResponse.Usage = buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
		responseData, err = common.Marshal(openaiResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
	case types.RelayFormatClaude:
		responseData = data
	}

	if claudeResponse.Usage != nil && claudeResponse.Usage.ServerToolUse != nil && claudeResponse.Usage.ServerToolUse.WebSearchRequests > 0 {
		c.Set("claude_web_search_requests", claudeResponse.Usage.ServerToolUse.WebSearchRequests)
	}

	service.IOCopyBytesGracefully(c, httpResp, responseData)
	return nil
}

func ClaudeHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	// Claude non-stream responses are JSON envelopes; bound the read so a
	// provider cannot force unbounded allocation.
	const maxClaudeResponseBodyBytes int64 = 64 << 20
	responseBody, err := common.ReadAllWithLimit(resp.Body, maxClaudeResponseBodyBytes)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if common.DebugEnabled {
		println("responseBody: ", string(responseBody))
	}
	handleErr := HandleClaudeResponseData(c, info, claudeInfo, resp, responseBody)
	if handleErr != nil {
		return nil, handleErr
	}
	return claudeInfo.Usage, nil
}
