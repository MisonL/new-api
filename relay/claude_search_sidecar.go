// 通道 B：Claude Code 内置 web_search 边车仿真（方案 v2.4 §3.4）。
//
// Claude Code 的 WebSearch 不走主对话 tools，而是另发一条自包含请求：
// 单个 web_search 工具经 tools 传入、tool_choice 指向该工具、单条 user 消息
// 正文为 "Perform a web search for the query: <q>"。识别三条全中后由网关
// 本地执行搜索并按 Anthropic SSE 事件序列应答，不发上游。
//
// dsh 的内置 web 搜索（dsh-web-search-deepseek）发同一条固定前缀与单个
// web_search 工具，但不带 tool_choice；缺省 tool_choice 且消息命中时按边车
// 形态处理，让 dsh 把上游地址指向本网关即可复用同一批后端。缺省 tool_choice
// 而消息不匹配的请求保持原透传，不改按 unmatched_tool_policy 处理。
//
// 识别只依赖请求形状，不依赖 system 提示词（客户端会改措辞，且 system 串
// 已随版本漂移）。工具命中而消息不匹配时：目标渠道适配器原样保留 Anthropic
// 工具的（Anthropic/AWS/Vertex）按基线透传；其余渠道按 unmatched_tool_policy
// 处理（reject 默认 400，strip 剥离后透传）。
//
// 失败语义：边车绝不自己写错误体/错误帧——返回带 SkipRetry 的 apiErr（不是
// ChannelError），由控制器 writeRelayErrorResponse 统一写出，避免双写。
package relay

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/search"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

const (
	// claudeSidecarQueryPrefix 是客户端边车请求的固定前缀（用于提取 query，
	// 不作为请求身份的唯一依据）。
	claudeSidecarQueryPrefix = "Perform a web search for the query:"
	claudeSidecarToolPrefix  = "web_search"
	claudeSidecarServerTool  = "web_search"
)

// claudeSidecarMatch 是三条件识别的结果。
type claudeSidecarMatch int

const (
	// claudeSidecarNoMatch 不是边车形态，走原 relay 路径。
	claudeSidecarNoMatch claudeSidecarMatch = iota
	// claudeSidecarFullMatch 三条全中，本地应答。
	claudeSidecarFullMatch
	// claudeSidecarPartialMatch 工具与 tool_choice 命中但消息不匹配：
	// 原生渠道透传，其余渠道按 unmatched_tool_policy 处理。
	claudeSidecarPartialMatch
)

// TryHandleClaudeSearchSidecar 在控制器重试循环内、模型预扣与 addUsedChannel
// 之前调用。handled=false 表示放行原 relay 路径；handled=true 时 apiErr==nil
// 表示响应已写出并完成结算，apiErr!=nil 表示失败（已退款，错误体由控制器
// 统一写出）。
func TryHandleClaudeSearchSidecar(c *gin.Context, info *relaycommon.RelayInfo) (bool, *types.NewAPIError) {
	if c == nil || info == nil {
		return false, nil
	}
	settings := operation_setting.GetSearchSetting()
	// 总开关优先于分开关；任一关闭都不进入识别，既有透传行为不变。
	if !settings.Enabled || !settings.EnableAnthropicSidecar {
		return false, nil
	}
	req, ok := info.Request.(*dto.ClaudeRequest)
	if !ok {
		return false, nil
	}
	match, query := matchClaudeSearchSidecar(req)
	switch match {
	case claudeSidecarFullMatch:
		return true, handleClaudeSearchSidecar(c, info, &settings, req, query)
	case claudeSidecarPartialMatch:
		if claudeSidecarChannelPreservesSearchTool(info) {
			// 原生渠道路由器不改写 tools：基线透传，由上游执行搜索。
			return false, nil
		}
		if settings.UnmatchedToolPolicy == "strip" {
			logger.LogInfo(c, "claude web_search tool stripped by unmatched_tool_policy=strip")
			req.Tools = nil
			req.ToolChoice = nil
			return false, nil
		}
		return true, types.NewErrorWithStatusCode(
			errors.New("内置 web_search 工具只支持边车形态：请求须只含单个 web_search 工具；tool_choice 指向该工具时消息也须为单条 \"Perform a web search for the query: ...\"（tool_choice 缺省时消息命中才按边车处理）；如需在普通对话中搜索请改用 /v1/search 端点，或把 unmatched_tool_policy 设为 strip"),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return false, nil
}

// matchClaudeSearchSidecar 实现三条件识别（保守判定，宁漏勿误）。
func matchClaudeSearchSidecar(req *dto.ClaudeRequest) (claudeSidecarMatch, string) {
	if req == nil {
		return claudeSidecarNoMatch, ""
	}
	rawTools := req.GetTools()
	if len(rawTools) != 1 {
		return claudeSidecarNoMatch, ""
	}
	normalTools, webSearchTools := dto.ProcessTools(rawTools)
	if len(normalTools) != 0 || len(webSearchTools) != 1 {
		return claudeSidecarNoMatch, ""
	}
	tool := webSearchTools[0]
	if !strings.HasPrefix(tool.Type, claudeSidecarToolPrefix) {
		return claudeSidecarNoMatch, ""
	}
	// tool_choice：Claude Code 显式给 type=tool + name；dsh 的内置 web 搜索
	// （dsh-web-search-deepseek）不带 tool_choice，其余两条与边车一致。缺省
	// tool_choice 只在消息条件也命中时才按边车处理；消息不匹配时仍按非边车
	// 放行，避免把普通请求（带 web_search 工具但没写 tool_choice）由透传改成
	// 按 unmatched_tool_policy 处理。
	choicePresent := req.ToolChoice != nil
	if choicePresent {
		choice, err := common.Any2Type[dto.ClaudeToolChoice](req.ToolChoice)
		if err != nil || choice.Type != "tool" || choice.Name != tool.Name {
			return claudeSidecarNoMatch, ""
		}
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" {
		if !choicePresent {
			return claudeSidecarNoMatch, ""
		}
		return claudeSidecarPartialMatch, ""
	}
	text := claudeSidecarMessageText(&req.Messages[0])
	if !strings.HasPrefix(text, claudeSidecarQueryPrefix) {
		if !choicePresent {
			return claudeSidecarNoMatch, ""
		}
		return claudeSidecarPartialMatch, ""
	}
	query := strings.TrimSpace(text[len(claudeSidecarQueryPrefix):])
	if query == "" {
		if !choicePresent {
			return claudeSidecarNoMatch, ""
		}
		return claudeSidecarPartialMatch, ""
	}
	return claudeSidecarFullMatch, query
}

// claudeSidecarMessageText 提取消息正文：字符串 content 或 text 块拼接。
func claudeSidecarMessageText(message *dto.ClaudeMessage) string {
	if message == nil {
		return ""
	}
	if message.IsStringContent() {
		if text, ok := message.Content.(string); ok {
			return text
		}
	}
	blocks, err := message.ParseContent()
	if err != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Text != nil {
			parts = append(parts, *block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// claudeSidecarChannelPreservesSearchTool 判定目标渠道适配器是否原样保留
// Anthropic 搜索工具：Anthropic/AWS/Vertex 三个适配器只在 Go 侧做消息转换，
// 不改写 tools（relay/relay_adaptor.go 中的注册）。
func claudeSidecarChannelPreservesSearchTool(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	switch info.ApiType {
	case constant.APITypeAnthropic, constant.APITypeAws, constant.APITypeVertexAi:
		return true
	default:
		return false
	}
}

// handleClaudeSearchSidecar 执行搜索、写出响应并结算。
func handleClaudeSearchSidecar(c *gin.Context, info *relaycommon.RelayInfo, settings *operation_setting.SearchSetting, req *dto.ClaudeRequest, query string) *types.NewAPIError {
	groupRatio := helper.HandleGroupRatio(c, info).GroupRatio
	// 计费 ModelName 口径：边车请求自带客户端 model（与通道 A 的 Codex 一致）。
	modelName := strings.TrimSpace(info.OriginModelName)
	if modelName == "" {
		modelName = strings.TrimSpace(req.Model)
	}
	if modelName == "" {
		modelName = "claude-search-sidecar"
	}
	snapshot, err := service.NewSearchPriceSnapshot(settings.BillingToolName, modelName, groupRatio)
	if err != nil {
		return claudeSidecarError(http.StatusInternalServerError, "search billing price is not configured: "+err.Error())
	}
	quota, err := service.ComputeSearchQuota(snapshot, 1)
	if err != nil {
		return claudeSidecarError(http.StatusInternalServerError, "search quota computation failed: "+err.Error())
	}
	if apiErr := service.ReserveSearchQuota(c, info, quota); apiErr != nil {
		// 预扣失败（余额不足 403 等）已是 *NewAPIError，就地补 SkipRetry。
		return types.NewError(apiErr, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}

	cacheScope := ""
	if settings.CacheEnabled {
		cacheScope = fmt.Sprintf("user:%d", info.UserId)
	}
	response, _, searchErr := search.SearchWithChain(c.Request.Context(), query, search.Options{}, search.ChainRequest{CacheScope: cacheScope})
	if searchErr != nil {
		service.RefundSearchQuota(c, info)
		if c.Request.Context().Err() != nil {
			return claudeSidecarError(http.StatusBadGateway, "client canceled the sidecar search request")
		}
		return claudeSidecarError(http.StatusBadGateway, "web search failed: "+searchErr.Error())
	}

	// 半开探针：边车未发上游，必须释放且不得被 finalize 记为成功。
	service.ReleaseChannelHealthProbe(c, info)

	toolUseID := claudeSidecarRandomID("srvtoolu_")
	messageID := claudeSidecarRandomID("msg_")
	toolName := claudeSidecarServerTool
	if name := claudeSidecarWebSearchToolName(req); name != "" {
		toolName = name
	}

	if !info.IsStream {
		c.JSON(http.StatusOK, claudeSidecarMessageJSON(messageID, req.Model, toolUseID, toolName, query, response.Results))
	} else if writeErr := writeClaudeSidecarStream(c, messageID, req.Model, toolUseID, toolName, query, response.Results); writeErr != nil {
		service.RefundSearchQuota(c, info)
		return claudeSidecarError(http.StatusBadGateway, "failed to write sidecar response: "+writeErr.Error())
	}

	// 响应全部写出并 Flush 成功后才进入结算；结算错误已按对账路径落日志，
	// 不影响已写出的成功响应（状态机：进入结算后禁止退款）。
	_, settleErr := service.SettleSearchQuota(c, info, service.SearchSettleRequest{
		Snapshot:       snapshot,
		ReservedQuota:  quota,
		ActualQuota:    quota,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       response.Provider,
	})
	if settleErr != nil {
		logger.LogError(c, "claude sidecar search settle error: "+settleErr.Error())
	}
	return nil
}

func claudeSidecarWebSearchToolName(req *dto.ClaudeRequest) string {
	if req == nil {
		return ""
	}
	_, webSearchTools := dto.ProcessTools(req.GetTools())
	if len(webSearchTools) != 1 {
		return ""
	}
	return strings.TrimSpace(webSearchTools[0].Name)
}

func claudeSidecarRandomID(prefix string) string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		panic("claude sidecar random id generation failed: " + err.Error())
	}
	return prefix + hex.EncodeToString(buffer)
}

func claudeSidecarError(status int, message string) *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeDoRequestFailed, status, types.ErrOptionWithSkipRetry())
}

// claudeSidecarResultBlocks 把搜索结果转成 web_search_tool_result 的 content 数组。
func claudeSidecarResultBlocks(results []search.Result) []map[string]any {
	blocks := make([]map[string]any, 0, len(results))
	for _, result := range results {
		block := map[string]any{
			"type":  "web_search_result",
			"title": result.Title,
			"url":   result.URL,
		}
		if strings.TrimSpace(result.Snippet) != "" {
			block["snippet"] = result.Snippet
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// claudeSidecarMessageJSON 生成非流式等价单条 message（与流式事件内容一致）。
func claudeSidecarMessageJSON(messageID, model, toolUseID, toolName, query string, results []search.Result) map[string]any {
	return map[string]any{
		"id":    messageID,
		"type":  "message",
		"role":  "assistant",
		"model": model,
		"content": []any{
			map[string]any{
				"type":  "server_tool_use",
				"id":    toolUseID,
				"name":  toolName,
				"input": map[string]any{"query": query},
			},
			map[string]any{
				"type":        "web_search_tool_result",
				"tool_use_id": toolUseID,
				"content":     claudeSidecarResultBlocks(results),
			},
		},
		"stop_reason":   "end_turn",
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 0, "output_tokens": 0},
	}
}

// writeClaudeSidecarStream 逐事件写出 Anthropic SSE 序列并 Flush。
// 事件形状固定：server_tool_use 与 web_search_tool_result 用同一 id，
// input_json_delta.partial_json 必须含字面键 "query"（客户端用正则抠查询）。
func writeClaudeSidecarStream(c *gin.Context, messageID, model, toolUseID, toolName, query string, results []search.Result) error {
	helper.SetEventStreamHeaders(c)

	partialJSON, err := common.Marshal(map[string]string{"query": query})
	if err != nil {
		return fmt.Errorf("marshal sidecar query payload failed: %w", err)
	}

	events := []struct {
		event   string
		payload map[string]any
	}{
		{
			event: "message_start",
			payload: map[string]any{
				"type": "message_start",
				"message": map[string]any{
					"id":            messageID,
					"type":          "message",
					"role":          "assistant",
					"model":         model,
					"content":       []any{},
					"stop_reason":   nil,
					"stop_sequence": nil,
					"usage":         map[string]any{"input_tokens": 0, "output_tokens": 0},
				},
			},
		},
		{
			event: "content_block_start",
			payload: map[string]any{
				"type":  "content_block_start",
				"index": 0,
				"content_block": map[string]any{
					"type":  "server_tool_use",
					"id":    toolUseID,
					"name":  toolName,
					"input": map[string]any{},
				},
			},
		},
		{
			event: "content_block_delta",
			payload: map[string]any{
				"type":  "content_block_delta",
				"index": 0,
				"delta": map[string]any{
					"type":         "input_json_delta",
					"partial_json": string(partialJSON),
				},
			},
		},
		{
			event: "content_block_stop",
			payload: map[string]any{
				"type":  "content_block_stop",
				"index": 0,
			},
		},
		{
			event: "content_block_start",
			payload: map[string]any{
				"type":  "content_block_start",
				"index": 1,
				"content_block": map[string]any{
					"type":        "web_search_tool_result",
					"tool_use_id": toolUseID,
					"content":     claudeSidecarResultBlocks(results),
				},
			},
		},
		{
			event: "content_block_stop",
			payload: map[string]any{
				"type":  "content_block_stop",
				"index": 1,
			},
		},
		{
			event: "message_delta",
			payload: map[string]any{
				"type":  "message_delta",
				"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
				"usage": map[string]any{"output_tokens": 0},
			},
		},
		{
			event:   "message_stop",
			payload: map[string]any{"type": "message_stop"},
		},
	}

	for _, item := range events {
		raw, marshalErr := common.Marshal(item.payload)
		if marshalErr != nil {
			return fmt.Errorf("marshal %s event failed: %w", item.event, marshalErr)
		}
		if _, writeErr := c.Writer.Write([]byte("event: " + item.event + "\ndata: " + string(raw) + "\n\n")); writeErr != nil {
			return fmt.Errorf("write %s event failed: %w", item.event, writeErr)
		}
		if flushErr := helper.FlushWriter(c); flushErr != nil {
			return fmt.Errorf("flush %s event failed: %w", item.event, flushErr)
		}
	}
	return nil
}
