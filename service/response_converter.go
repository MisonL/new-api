package service

import (
	"fmt"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func ConvertResponse(c *gin.Context, info *relaycommon.RelayInfo, target types.RelayFormat, response any) (*relayconvert.ResponseResult, error) {
	// §9.1 第 2 条裁定=保留本地严格性：OpenAI→Claude 非流式响应在此统一前置
	// 校验（多 choice / content 数组白名单 / tool_calls 严格解析），所有生产
	// 调用点都经本包装层进入 relaykit。
	if target == types.RelayFormatClaude {
		// 值形态同样要校验：relaykit 的 inferResponseRelayFormat 同时接受
		// *dto.OpenAITextResponse 与 dto.OpenAITextResponse，只认指针会让值
		// 传参的调用点静默绕过严格层。
		switch typed := response.(type) {
		case *dto.OpenAITextResponse:
			if validateErr := ValidateOpenAITextResponseForClaude(typed); validateErr != nil {
				return nil, fmt.Errorf("claude response validation: %w", validateErr)
			}
		case dto.OpenAITextResponse:
			if validateErr := ValidateOpenAITextResponseForClaude(&typed); validateErr != nil {
				return nil, fmt.Errorf("claude response validation: %w", validateErr)
			}
		}
	}
	result, err := relayconvert.ConvertResponse(c, info, target, response)
	if result != nil {
		info.RecordConversionDiagnostics(c, result.Diagnostics)
	}
	return result, err
}

func ConvertStreamResponse(c *gin.Context, info *relaycommon.RelayInfo, target types.RelayFormat, response any) (*relayconvert.ResponseResult, error) {
	result, err := relayconvert.ConvertStreamResponse(c, info, target, response)
	if result != nil {
		info.RecordConversionDiagnostics(c, result.Diagnostics)
	}
	return result, err
}

func ConvertStreamResponseChunk(c *gin.Context, info *relaycommon.RelayInfo, state *relayconvert.ResponseStreamState, response any) ([]relayconvert.ResponseResult, error) {
	results, err := relayconvert.ConvertStreamResponseChunk(c, info, state, response)
	if state != nil {
		info.RecordConversionDiagnostics(c, state.Diagnostics())
	}
	return results, err
}

func FinalizeStreamResponse(c *gin.Context, info *relaycommon.RelayInfo, state *relayconvert.ResponseStreamState) ([]relayconvert.ResponseResult, error) {
	results, err := relayconvert.FinalizeStreamResponse(c, info, state)
	if state != nil {
		info.RecordConversionDiagnostics(c, state.Diagnostics())
	}
	return results, err
}
