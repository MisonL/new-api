package service

import (
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
)

// 本文件是协议转换 facade（设计稿 12.20 / 12.20.1 C1，形态 C 照抄上游终态）：
// 5 个旧包装保留旧签名、函数体只有一行转发 relaykit；请求方向的
// ClaudeToOpenAIRequest / GeminiToOpenAIRequest 两个同名 shim 在
// request_converter.go（C2），4 个 *WithError 变体已随切换删除（第 2 项）。

func NormalizeCacheCreationSplit(totalTokens int, tokens5m int, tokens1h int) (int, int) {
	return relayconvert.NormalizeCacheCreationSplit(totalTokens, tokens5m, tokens1h)
}

func StreamResponseOpenAI2Claude(openAIResponse *dto.ChatCompletionsStreamResponse, info *relaycommon.RelayInfo) []*dto.ClaudeResponse {
	return relayconvert.StreamResponseOpenAI2Claude(openAIResponse, info)
}

func ResponseOpenAI2Claude(openAIResponse *dto.OpenAITextResponse, info *relaycommon.RelayInfo) *dto.ClaudeResponse {
	return relayconvert.ResponseOpenAI2Claude(openAIResponse, info)
}

func ResponseOpenAI2Gemini(openAIResponse *dto.OpenAITextResponse, info *relaycommon.RelayInfo) *dto.GeminiChatResponse {
	return relayconvert.ResponseOpenAI2Gemini(openAIResponse, info)
}

func StreamResponseOpenAI2Gemini(openAIResponse *dto.ChatCompletionsStreamResponse, info *relaycommon.RelayInfo) *dto.GeminiChatResponse {
	return relayconvert.StreamResponseOpenAI2Gemini(openAIResponse, info)
}

// IsDeepSeekModelName / HasDeepSeekModelName 是宿主侧差异（设计稿 12.4.5，
// 不进 relaykit）：实现已移到 relay/common（转换设置快照的钩子也要用同一份
// 判定），这里保留原导出名作为一行转发，调用点与测试零改动。
func IsDeepSeekModelName(model string) bool {
	return relaycommon.IsDeepSeekModelName(model)
}

func HasDeepSeekModelName(model string, info *relaycommon.RelayInfo) bool {
	return relaycommon.HasDeepSeekModelName(model, info)
}
