package gemini

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 本文件承载通道级 Gemini→OpenAI 响应方向（设计稿 9.2.3）在批 2 的落地形态：
// 本地严格语义前置 + relaykit 转换。relaykit 的转换器把未知 finishReason 归为
// content_filter、静默忽略不可表示的 part、给无 ID 的 functionCall 生成随机
// UUID。调用 relaykit 之前先复检本地仍裁定为「保留」的严格性，并预填确定性 ID
// （9.2.3 #8 的裁定：保留本地确定性，随机 UUID 会让重放/重试的调用 ID 漂移）。
// 批 3 裁定 9.2.3 全部保留本地严格性，本文件即最终形态。

// validateGeminiChatResponseForOpenAI 复检本地严格语义：
//   - 9.2.3 #1：nil 响应报错（relaykit 会 nil 解引用）；
//   - 9.2.3 #2：未知 finishReason 报错（relaykit 归为 content_filter）；
//   - 9.2.3 #3：part 形状与不可表示字段（validateGeminiResponsePartForOpenAI）；
//   - 9.2.3 #4/#5a/#5b：inlineData 的 MIME 校验（空值报错；非 image 报错——
//     非流式 relaykit 会降级为 [media] 文本、流式会静默丢弃）；
//   - 9.2.3 #6/#7：functionCall 缺 name / arguments 非 JSON object 报错。
func validateGeminiChatResponseForOpenAI(response *dto.GeminiChatResponse) error {
	if response == nil {
		return errors.New("Gemini response is nil")
	}
	for _, candidate := range response.Candidates {
		if candidate.FinishReason != nil {
			if _, err := geminiFinishReasonToOpenAI(*candidate.FinishReason); err != nil {
				return fmt.Errorf("candidate[%d]: %w", candidate.Index, err)
			}
		}
		for partIndex, part := range candidate.Content.Parts {
			if err := validateGeminiResponsePartForOpenAI(part, candidate.Index, partIndex); err != nil {
				return err
			}
			if part.InlineData != nil {
				if strings.TrimSpace(part.InlineData.MimeType) == "" || strings.TrimSpace(part.InlineData.Data) == "" {
					return fmt.Errorf("candidate[%d] inlineData requires mimeType and data", candidate.Index)
				}
				if !strings.HasPrefix(strings.ToLower(part.InlineData.MimeType), "image/") {
					return fmt.Errorf("candidate[%d] inlineData MIME type %q cannot be represented by OpenAI Chat Completions", candidate.Index, part.InlineData.MimeType)
				}
			}
			if part.FunctionCall != nil {
				if _, err := getResponseToolCallWithError(&part); err != nil {
					return fmt.Errorf("candidate[%d] functionCall: %w", candidate.Index, err)
				}
			}
		}
	}
	return nil
}

// assignGeminiResponseToolCallIDs 预填本地确定性合成 ID（9.2.3 #8 裁定：保留）。
// relaykit 的 geminiResponseToolCall 在 ID 为空时生成随机 UUID；预填后原样透传。
// 流式与非流式沿用各自的本地公式（流式带内容指纹，见调用点注释）。
func assignGeminiResponseToolCallIDs(response *dto.GeminiChatResponse, streaming bool) {
	if response == nil {
		return
	}
	for _, candidate := range response.Candidates {
		toolCallOrdinal := 0
		for _, part := range candidate.Content.Parts {
			if part.FunctionCall == nil {
				continue
			}
			if strings.TrimSpace(part.FunctionCall.ID) == "" {
				if streaming {
					// 合成 ID 必须同时满足两件事（本地原注释）：
					//  1) 同一个 functionCall 若在多个 chunk 里重复出现，ID 要一致；
					//  2) 不同调用即使落在相同位置，ID 也必须不同。
					// 因此身份取自「内容」（函数名 + 参数），而不是位置。
					part.FunctionCall.ID = fmt.Sprintf("call_gemini_%d_%d_%s",
						candidate.Index, toolCallOrdinal, geminiToolCallContentFingerprint(part.FunctionCall))
				} else {
					part.FunctionCall.ID = fmt.Sprintf("call_gemini_%d_%d", candidate.Index, toolCallOrdinal)
				}
			}
			toolCallOrdinal++
		}
	}
}
