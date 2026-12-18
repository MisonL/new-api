package service

import (
	"context"
	"fmt"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// ginContextKey 把入口处的 *gin.Context 随 context 链带进 relaykit。
// relaykit 的请求管线会用 context.WithValue 包装上下文（convdiag.WithCollector），
// 包装后 ctx.(*gin.Context) 断言必然失败；媒体解析钩子必须拿回 gin 上下文，
// 否则请求内去重与请求结束清理（registerSourceForCleanup / CleanupFileSources）
// 都会失效（LOCAL_PATCHES P-4.40）。
type ginContextKey struct{}

func withGinContext(c *gin.Context) context.Context {
	if c == nil {
		return context.Background()
	}
	return context.WithValue(c, ginContextKey{}, c)
}

func ginContextFrom(ctx context.Context) *gin.Context {
	if ctx == nil {
		return nil
	}
	if ginCtx, ok := ctx.(*gin.Context); ok {
		return ginCtx
	}
	ginCtx, _ := ctx.Value(ginContextKey{}).(*gin.Context)
	return ginCtx
}

func init() {
	relayconvert.SetMediaResolver(relayconvert.MediaResolver{
		// relayconvert is gin-free; recover the gin context when the caller
		// passed one so file caching/cleanup keeps working.
		GetBase64Data: func(ctx context.Context, source types.FileSource, reason ...string) (string, string, error) {
			return GetBase64Data(ginContextFrom(ctx), source, reason...)
		},
		DecodeBase64FileData: DecodeBase64FileData,
		// 宿主自带扩展名 → MIME 表；渲染文件块时用于三级探测的第二级。
		MimeTypeByExtension: GetMimeTypeByExtension,
	})
}

func ConvertRequest(c *gin.Context, info *relaycommon.RelayInfo, target types.RelayFormat, request any) (*relayconvert.RequestResult, error) {
	result, err := relayconvert.ConvertRequest(withGinContext(c), info, target, request)
	if result != nil {
		info.RecordConversionDiagnostics(c, result.Diagnostics)
	}
	return result, err
}

func ConvertRequestByID(c *gin.Context, info *relaycommon.RelayInfo, converter string, request any) (*relayconvert.RequestResult, error) {
	result, err := relayconvert.ConvertRequestByID(withGinContext(c), info, converter, request)
	if result != nil {
		info.RecordConversionDiagnostics(c, result.Diagnostics)
	}
	return result, err
}

func ConvertRequestVia(c *gin.Context, info *relaycommon.RelayInfo, request any, path ...types.RelayFormat) (*relayconvert.RequestResult, error) {
	result, err := relayconvert.ConvertRequestVia(withGinContext(c), info, request, path...)
	if result != nil {
		info.RecordConversionDiagnostics(c, result.Diagnostics)
	}
	return result, err
}

// ClaudeToOpenAIRequest 是 Claude→OpenAI Chat 请求转换的同名 shim。入口先跑
// 宿主对 gemini/Claude 请求的严格校验不在此函数：Claude 方向的校验由补丁 1
// （thinking/opaque 语义）与 relaykit 严格转换器承担。
func ClaudeToOpenAIRequest(claudeRequest dto.ClaudeRequest, info *relaycommon.RelayInfo) (*dto.GeneralOpenAIRequest, error) {
	result, err := ConvertRequest(nil, info, types.RelayFormatOpenAI, &claudeRequest)
	if err != nil {
		return nil, err
	}
	openAIRequest, ok := result.Value.(*dto.GeneralOpenAIRequest)
	if !ok {
		return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
	}
	return openAIRequest, nil
}

// GeminiToOpenAIRequest 是 Gemini→OpenAI Chat 请求转换的同名 shim。relaykit
// 的转换器丢弃了本地严格校验（9.2.4 的 10 条），切换同批的前置校验先跑
// validateGeminiRequestForOpenAIConversion 保持本地 fail-closed 行为；
// 批 3 裁定 9.2.4 全部保留本地语义，本 shim 即最终形态。
func GeminiToOpenAIRequest(geminiRequest *dto.GeminiChatRequest, info *relaycommon.RelayInfo) (*dto.GeneralOpenAIRequest, error) {
	if info == nil {
		return nil, fmt.Errorf("relay info is required for Gemini conversion")
	}
	if err := validateGeminiRequestForOpenAIConversion(geminiRequest); err != nil {
		return nil, err
	}
	// 批 3（9.2.4 裁定=保留本地语义）：校验后归一化历史（role/name/id 去空白、
	// 空 functionCall id 生成 call_N、functionResponse 与 functionCall 配对并
	// 回填名字/ID），再交给 relaykit 转换。原对象不被改动。
	preparedRequest, prepareErr := prepareGeminiRequestForOpenAI(geminiRequest)
	if prepareErr != nil {
		return nil, prepareErr
	}
	result, err := ConvertRequest(nil, info, types.RelayFormatOpenAI, preparedRequest)
	if err != nil {
		return nil, err
	}
	openAIRequest, ok := result.Value.(*dto.GeneralOpenAIRequest)
	if !ok {
		return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
	}
	return openAIRequest, nil
}
