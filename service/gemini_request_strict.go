package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 本文件承载 Gemini→OpenAI 请求方向的入口前置校验（设计稿 9.2.4、处置清单
// 第 18 项的 shim 前置半边）。relaykit 的
// GeminiGenerateContentRequestToOpenAIChat 丢弃了本地 GeminiToOpenAIRequest
// 的 35 个错误点中的绝大多数；切换同批先把本地校验放在 shim 调 relaykit
// 之前执行。批 3 裁定 9.2.4 全部保留本地严格性，本文件即最终形态。

// validateGeminiRequestForOpenAIConversion 在调用 relaykit 转换前复检本地
// 严格语义。保留的条目（批 3 裁定全部保留）：
//   - 9.2.4 #1：nil 请求/nil info 报错（info 在 shim 已判）；
//   - 9.2.4 #2：未知 role 报错（本地注释明写不得静默重解释为 user）；
//   - 9.2.4 #3：part 多内容字段 / thought 混排 / 不可表示字段 / functionResponse
//     元数据（原 validateGeminiRequestPartForOpenAI 的 8 条）；
//   - 9.2.4 #4：functionCall.ID 重复；
//   - 9.2.4 #5：functionCall/functionResponse 缺 name；
//   - 9.2.4 #6：functionResponse 引用未知 ID / name 不匹配；
//   - 9.2.4 #7：GenerationConfig 不可表示字段与越界值；
//   - 9.2.4 #8：topK / stopSequences / candidateCount 越界（不静默截断）；
//   - 9.2.4 #9：server-side tool / functionDeclarations 解析失败 / 缺 name；
//   - 9.2.4 #10：systemInstruction role / part / 内容校验。
func validateGeminiRequestForOpenAIConversion(geminiRequest *dto.GeminiChatRequest) error {
	if geminiRequest == nil {
		return fmt.Errorf("Gemini request is nil")
	}

	// 9.2.4 #7：GenerationConfig 的不可表示字段与 responseMimeType 白名单。
	if len(geminiRequest.GenerationConfig.ResponseModalities) > 0 {
		for _, modality := range geminiRequest.GenerationConfig.ResponseModalities {
			if strings.ToUpper(strings.TrimSpace(modality)) != "TEXT" {
				return fmt.Errorf("Gemini response modality %q cannot be represented by OpenAI Chat Completions", modality)
			}
		}
	}
	if geminiJSONFieldEnabled(geminiRequest.GenerationConfig.SpeechConfig) {
		return fmt.Errorf("Gemini speechConfig cannot be represented by OpenAI Chat Completions")
	}
	if geminiJSONFieldEnabled(geminiRequest.GenerationConfig.ImageConfig) {
		return fmt.Errorf("Gemini imageConfig cannot be represented by OpenAI Chat Completions")
	}
	if geminiRequest.GenerationConfig.ResponseMimeType != "" &&
		geminiRequest.GenerationConfig.ResponseMimeType != "application/json" {
		return fmt.Errorf("Gemini responseMimeType %q cannot be represented by OpenAI Chat Completions", geminiRequest.GenerationConfig.ResponseMimeType)
	}
	if geminiRequest.GenerationConfig.ResponseSchema != nil || geminiJSONFieldEnabled(geminiRequest.GenerationConfig.ResponseJsonSchema) {
		var schema any = geminiRequest.GenerationConfig.ResponseSchema
		if schema == nil {
			var decoded any
			if err := common.Unmarshal(geminiRequest.GenerationConfig.ResponseJsonSchema, &decoded); err != nil {
				return fmt.Errorf("failed to parse Gemini responseJsonSchema: %w", err)
			}
			schema = decoded
		}
		schemaBytes, schemaErr := common.Marshal(schema)
		if schemaErr != nil {
			return fmt.Errorf("failed to encode Gemini response schema: %w", schemaErr)
		}
		if common.GetJsonType(schemaBytes) != "object" {
			return fmt.Errorf("Gemini response schema must be a JSON object")
		}
	}

	// 9.2.4 #8：生成参数越界（relaykit 会静默截断 stopSequences 到 4）。
	if geminiRequest.GenerationConfig.TopK != nil {
		topK := *geminiRequest.GenerationConfig.TopK
		if topK < 0 || topK != float64(int(topK)) {
			return fmt.Errorf("Gemini topK must be a non-negative integer")
		}
	}
	if len(geminiRequest.GenerationConfig.StopSequences) > 4 {
		return fmt.Errorf("Gemini stopSequences has %d entries; OpenAI supports at most 4", len(geminiRequest.GenerationConfig.StopSequences))
	}
	for index, stop := range geminiRequest.GenerationConfig.StopSequences {
		if strings.TrimSpace(stop) == "" {
			return fmt.Errorf("Gemini stopSequences[%d] must not be empty", index)
		}
	}
	if geminiRequest.GenerationConfig.CandidateCount != nil && *geminiRequest.GenerationConfig.CandidateCount <= 0 {
		return fmt.Errorf("Gemini candidateCount must be a positive integer")
	}

	// 9.2.4 #2/#3/#5/#6：逐内容逐 part 校验 role、part 形状与 function
	// 关联完整性。ID 关联与兜底 ID 生成本身交给 relaykit 的
	// geminiFunctionCallHistory，这里只保留「报错不兜底」的部分。
	callNamesByID := make(map[string]string)
	type pendingCall struct {
		id   string
		name string
	}
	var pendingCalls []pendingCall
	consumedIDs := make(map[string]bool)
	consumedByIndex := make(map[int]bool)
	for contentIndex, content := range geminiRequest.Contents {
		if _, err := validateGeminiRoleForOpenAI(content.Role); err != nil {
			return fmt.Errorf("Gemini contents[%d]: %w", contentIndex, err)
		}
		for partIndex, part := range content.Parts {
			if err := validateGeminiRequestPartForOpenAI(part, contentIndex, partIndex); err != nil {
				return err
			}
			if call := part.FunctionCall; call != nil {
				functionName := strings.TrimSpace(call.FunctionName)
				// 9.2.4 #5
				if functionName == "" {
					return fmt.Errorf("gemini functionCall name is required")
				}
				// 9.2.4 #4
				callID := strings.TrimSpace(call.ID)
				if callID != "" {
					if _, exists := callNamesByID[callID]; exists {
						return fmt.Errorf("gemini functionCall id %q is duplicated", callID)
					}
					callNamesByID[callID] = functionName
				}
				pendingCalls = append(pendingCalls, pendingCall{id: callID, name: functionName})
			}
			if response := part.FunctionResponse; response != nil {
				functionName := strings.TrimSpace(response.Name)
				// 9.2.4 #6：显式 ID 必须能对上已见 functionCall 且只消费一次；
				// 无 ID 时按名字配对一个尚未消费的 pending 调用（基线语义）。
				// Gemini SDK 回传的 id 常是 JSON 编码字符串（原始字节带引号）。
				callID, idErr := normalizeGeminiFunctionResponseID(response.ID)
				if idErr != nil {
					return fmt.Errorf("gemini contents[%d].parts[%d]: %w", contentIndex, partIndex, idErr)
				}
				if callID != "" {
					callName, known := callNamesByID[callID]
					if !known {
						return fmt.Errorf("gemini functionResponse references unknown functionCall id %q", callID)
					}
					if functionName != "" && callName != functionName {
						return fmt.Errorf("gemini functionResponse %q does not match functionCall %q", functionName, callName)
					}
					if consumedIDs[callID] {
						return fmt.Errorf("gemini functionResponse for %q has no pending functionCall", callID)
					}
					consumedIDs[callID] = true
				} else {
					if functionName == "" {
						return fmt.Errorf("gemini functionResponse name is required")
					}
					match := -1
					for i, call := range pendingCalls {
						if !consumedByIndex[i] && call.name == functionName {
							match = i
							break
						}
					}
					if match < 0 {
						return fmt.Errorf("gemini functionResponse %q cannot match a functionCall", functionName)
					}
					consumedByIndex[match] = true
				}
			}
		}
	}

	// 9.2.4 #9：server-side tool 与 functionDeclarations。
	geminiTools, err := parseGeminiTools(geminiRequest.Tools)
	if err != nil {
		return err
	}
	for toolIndex, tool := range geminiTools {
		if tool.GoogleSearch != nil || tool.GoogleSearchRetrieval != nil || tool.CodeExecution != nil || tool.URLContext != nil {
			return fmt.Errorf("Gemini tools[%d] contains a server-side tool that cannot be represented by OpenAI Chat Completions", toolIndex)
		}
		if tool.FunctionDeclarations != nil {
			functionDeclarations, err := common.Any2Type[[]dto.FunctionRequest](tool.FunctionDeclarations)
			if err != nil {
				return fmt.Errorf("failed to parse Gemini tools[%d].functionDeclarations: %w", toolIndex, err)
			}
			for functionIndex, function := range functionDeclarations {
				if strings.TrimSpace(function.Name) == "" {
					return fmt.Errorf("Gemini tools[%d].functionDeclarations[%d].name is required", toolIndex, functionIndex)
				}
			}
		}
	}

	// 9.2.4 #10：systemInstruction role / part / 内容。
	if geminiRequest.SystemInstructions != nil {
		switch geminiRequest.SystemInstructions.Role {
		case "", "system", "user":
		default:
			return fmt.Errorf("Gemini systemInstruction role %q is not supported", geminiRequest.SystemInstructions.Role)
		}
		for index, part := range geminiRequest.SystemInstructions.Parts {
			if part.Thought || part.FunctionCall != nil || part.FunctionResponse != nil || part.ExecutableCode != nil || part.CodeExecutionResult != nil || part.InlineData != nil || part.FileData != nil {
				return fmt.Errorf("Gemini systemInstruction part[%d] is not supported by OpenAI Chat Completions", index)
			}
			if part.Text == "" {
				return fmt.Errorf("Gemini systemInstruction part[%d] has no supported content", index)
			}
		}
	}

	// 9.2.4 #7 剩余项：toolConfig 的不可表示值（relaykit 静默忽略）。
	if geminiRequest.ToolConfig != nil {
		if err := validateGeminiToolConfigForOpenAI(geminiRequest.ToolConfig); err != nil {
			return err
		}
	}

	return nil
}

// validateGeminiRoleForOpenAI 是 9.2.4 #2 的本地严格语义：未知 role 报错，
// 空串显式归 user，绝不把未知 role 静默重解释为 user。
func validateGeminiRoleForOpenAI(geminiRole string) (string, error) {
	switch strings.TrimSpace(geminiRole) {
	case "user":
		return "user", nil
	case "model":
		return "assistant", nil
	case "function":
		return "function", nil
	case "":
		// Gemini omits role on some first-turn requests. Treat an omitted role
		// as user, but never reinterpret an unknown role as user.
		return "user", nil
	default:
		return "", fmt.Errorf("role %q is not supported by OpenAI Chat Completions", geminiRole)
	}
}

// validateGeminiToolConfigForOpenAI 复检 toolConfig（9.2.4 #7 的剩余项，
// 原实现是 geminiToolConfigToOpenAIToolChoice 的报错分支；正向映射本身交给
// relaykit）。
func validateGeminiToolConfigForOpenAI(config *dto.ToolConfig) error {
	if config == nil {
		return nil
	}
	if config.RetrievalConfig != nil {
		return fmt.Errorf("Gemini retrieval tool configuration cannot be represented by OpenAI Chat Completions")
	}
	if config.IncludeServerSideToolInvocations != nil {
		return fmt.Errorf("Gemini includeServerSideToolInvocations cannot be represented by OpenAI Chat Completions")
	}
	if config.FunctionCallingConfig == nil {
		return nil
	}
	functionConfig := config.FunctionCallingConfig
	mode := strings.ToUpper(strings.TrimSpace(string(functionConfig.Mode)))
	switch mode {
	case "AUTO", "NONE":
		if len(functionConfig.AllowedFunctionNames) > 0 {
			return fmt.Errorf("Gemini functionCallingConfig.allowedFunctionNames is only supported with mode ANY")
		}
		return nil
	case "ANY":
		if len(functionConfig.AllowedFunctionNames) == 0 {
			return nil
		}
		if len(functionConfig.AllowedFunctionNames) != 1 || strings.TrimSpace(functionConfig.AllowedFunctionNames[0]) == "" {
			return fmt.Errorf("Gemini functionCallingConfig.allowedFunctionNames must contain exactly one non-empty name for OpenAI Chat Completions")
		}
		return nil
	case "":
		return fmt.Errorf("Gemini functionCallingConfig.mode is required")
	default:
		return fmt.Errorf("Gemini functionCallingConfig.mode %q is not supported by OpenAI Chat Completions", functionConfig.Mode)
	}
}

// geminiJSONFieldEnabled 从 service/convert.go 原样迁入。
func geminiJSONFieldEnabled(raw common.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false
	}
	switch common.GetJsonType([]byte(trimmed)) {
	case "object":
		var object map[string]any
		if err := common.Unmarshal([]byte(trimmed), &object); err != nil {
			return true
		}
		return len(object) > 0
	case "array":
		var array []common.RawMessage
		if err := common.Unmarshal([]byte(trimmed), &array); err != nil {
			return true
		}
		return len(array) > 0
	default:
		return true
	}
}

// parseGeminiTools 从 service/convert.go 原样迁入。
func parseGeminiTools(raw common.RawMessage) ([]dto.GeminiChatTool, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || common.GetJsonType(raw) == "null" {
		return nil, nil
	}

	switch common.GetJsonType(raw) {
	case "array":
		var tools []dto.GeminiChatTool
		if err := common.Unmarshal(raw, &tools); err != nil {
			return nil, fmt.Errorf("failed to parse Gemini tools: %w", err)
		}
		return tools, nil
	case "object":
		var tool dto.GeminiChatTool
		if err := common.Unmarshal(raw, &tool); err != nil {
			return nil, fmt.Errorf("failed to parse Gemini tool: %w", err)
		}
		return []dto.GeminiChatTool{tool}, nil
	default:
		return nil, fmt.Errorf("Gemini tools must be an object or array")
	}
}

// validateGeminiRequestPartForOpenAI 从 service/convert.go 原样迁入
// （9.2.4 #3 的 8 条报错）。
func validateGeminiRequestPartForOpenAI(part dto.GeminiPart, contentIndex int, partIndex int) error {
	coreFields := 0
	if part.Text != "" {
		coreFields++
	}
	if part.InlineData != nil {
		coreFields++
	}
	if part.FunctionCall != nil {
		coreFields++
	}
	if part.FunctionResponse != nil {
		coreFields++
	}
	if part.FileData != nil {
		coreFields++
	}
	if part.ExecutableCode != nil {
		coreFields++
	}
	if part.CodeExecutionResult != nil {
		coreFields++
	}
	if part.ExecutableCode != nil || part.CodeExecutionResult != nil {
		return fmt.Errorf("Gemini contents[%d].parts[%d] contains a field that cannot be represented by OpenAI Chat Completions", contentIndex, partIndex)
	}
	if part.InlineData != nil && (strings.TrimSpace(part.InlineData.MimeType) == "" || strings.TrimSpace(part.InlineData.Data) == "") {
		return fmt.Errorf("Gemini contents[%d].parts[%d] inlineData requires mimeType and data", contentIndex, partIndex)
	}
	if part.FileData != nil && strings.TrimSpace(part.FileData.FileUri) == "" {
		return fmt.Errorf("Gemini contents[%d].parts[%d] fileData requires fileUri", contentIndex, partIndex)
	}
	if coreFields == 0 && !part.Thought && len(part.ThoughtSignature) == 0 {
		return fmt.Errorf("Gemini contents[%d].parts[%d] has no supported content", contentIndex, partIndex)
	}
	if coreFields > 1 {
		return fmt.Errorf("Gemini contents[%d].parts[%d] contains multiple content fields", contentIndex, partIndex)
	}
	if part.Thought && (part.InlineData != nil || part.FunctionCall != nil || part.FunctionResponse != nil || part.FileData != nil || part.ExecutableCode != nil || part.CodeExecutionResult != nil) {
		return fmt.Errorf("Gemini contents[%d].parts[%d] thought cannot be combined with non-text content", contentIndex, partIndex)
	}
	// thoughtSignature 只绑定 Gemini 侧的思考链，不含内容；gemini-cli 在多轮
	// 工具流程中会把上一轮响应的 parts 原样回传。OpenAI 没有对应字段，转换时
	// 丢弃即可（与 Gemini 文档一致：签名不匹配时模型不会失败，只是失去缓存命中）。
	if len(part.MediaResolution) > 0 && common.GetJsonType(part.MediaResolution) != "null" {
		return fmt.Errorf("Gemini contents[%d].parts[%d].mediaResolution cannot be represented by OpenAI Chat Completions", contentIndex, partIndex)
	}
	if len(part.VideoMetadata) > 0 && common.GetJsonType(part.VideoMetadata) != "null" {
		return fmt.Errorf("Gemini contents[%d].parts[%d].videoMetadata cannot be represented by OpenAI Chat Completions", contentIndex, partIndex)
	}
	if functionResponse := part.FunctionResponse; functionResponse != nil {
		if len(functionResponse.WillContinue) > 0 && common.GetJsonType(functionResponse.WillContinue) != "null" {
			return fmt.Errorf("Gemini contents[%d].parts[%d].functionResponse.willContinue cannot be represented by OpenAI Chat Completions", contentIndex, partIndex)
		}
		if len(functionResponse.Scheduling) > 0 && common.GetJsonType(functionResponse.Scheduling) != "null" {
			return fmt.Errorf("Gemini contents[%d].parts[%d].functionResponse.scheduling cannot be represented by OpenAI Chat Completions", contentIndex, partIndex)
		}
		if len(functionResponse.Parts) > 0 && common.GetJsonType(functionResponse.Parts) != "null" {
			return fmt.Errorf("Gemini contents[%d].parts[%d].functionResponse.parts cannot be represented by OpenAI Chat Completions", contentIndex, partIndex)
		}
	}
	return nil
}

// normalizeGeminiFunctionResponseID 把 JSON 编码的 functionResponse id 反解
// 成裸字符串：缺省、空串与 null 视为未提供（返回空串，走按名配对）；合法
// JSON 字符串按值返回；数字等其它 JSON 类型报错，不静默改写类型。
func normalizeGeminiFunctionResponseID(rawID json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(rawID))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	var decoded string
	if err := common.Unmarshal(rawID, &decoded); err != nil {
		return "", fmt.Errorf("gemini functionResponse id must be a string, got %s", trimmed)
	}
	return strings.TrimSpace(decoded), nil
}
