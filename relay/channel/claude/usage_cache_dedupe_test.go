// Anthropic 兼容上游把缓存折进 usage.input_tokens 时的渠道级判重。
//
// Anthropic 规范定义 input_tokens 不含 cache_read/cache_creation，
// buildOpenAIStyleUsageFromClaudeUsage 与 service/text_quota.go 都按此口径
// 再加一次缓存，遇到「已折入又单列 cache」的上游会把缓存段计两遍：对客
// prompt_tokens 约 2 倍、计费基数与 tiered 表达式 p 变量同时重复计缓存段。
//
// 本文件钉住重做后的口径：
//   - 渠道声明 claude_usage_cache_scope 决定扣哪几组缓存，缺省不扣；
//   - 归一化发生在上游 usage 入库点，计费、日志、OpenAI 转换、原生 Claude
//     对客 payload 四条出口同源，不再出现「客户端读到的还是翻倍值」；
//     客户端与网关必须看到同一个 input_tokens；
//   - 透传体（pass_through_body_enabled / 全局透传）不改对客 payload；
//   - 开关关闭时对守规范上游逐字节不改写任何帧。
package claude

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	cacheDedupeModel = "claude-sonnet-4"
	// cacheDedupeRealContext 是这组用例里请求的真实上下文总量：
	// 新内容 1000 + 缓存命中 5000。
	cacheDedupeRealContext = 6000
	cacheDedupeCacheRead   = 5000
	cacheDedupeNewInput    = 1000
)

func newClaudeCacheScopeInfo(
	t *testing.T,
	scope string,
	relayFormat types.RelayFormat,
) (*gin.Context, *httptest.ResponseRecorder, *relaycommon.RelayInfo, *ClaudeResponseInfo) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)

	info := &relaycommon.RelayInfo{
		OriginModelName:    cacheDedupeModel,
		IsStream:           true,
		ShouldIncludeUsage: true,
		RelayFormat:        relayFormat,
	}
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelId:         217,
		UpstreamModelName: cacheDedupeModel,
		ChannelOtherSettings: dto.ChannelOtherSettings{
			ClaudeUsageCacheScope: scope,
		},
	}
	claudeInfo := &ClaudeResponseInfo{
		ResponseId:     "msg_cache_dedupe",
		Created:        1,
		Model:          cacheDedupeModel,
		Usage:          &dto.Usage{},
		Done:           true,
		SawMessageStop: true,
	}
	claudeInfo.ResponseText.WriteString("hello")
	return c, rec, info, claudeInfo
}

// inclusiveMessageStartFrame 复现 2026-12-22 生产 217 渠道实测形态：真实
// 上下文 6000、缓存命中 5000，上游把 5000 折进 input_tokens=6000 又单列
// cache_read_input_tokens=5000。
func inclusiveMessageStartFrame(input, cacheRead, cacheCreation int) string {
	return fmt.Sprintf(
		`{"type":"message_start","message":{"id":"msg_cache_dedupe","type":"message","role":"assistant","model":%q,`+
			`"content":[],"usage":{"input_tokens":%d,"cache_read_input_tokens":%d,`+
			`"cache_creation_input_tokens":%d,"output_tokens":0}}}`,
		cacheDedupeModel, input, cacheRead, cacheCreation)
}

func inclusiveMessageDeltaFrame(input, output, cacheRead, cacheCreation int) string {
	return fmt.Sprintf(
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},`+
			`"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,`+
			`"cache_creation_input_tokens":%d}}`,
		input, output, cacheRead, cacheCreation)
}

// sseFrameData 取回指定事件类型被下发的那一帧 data 原文，用于逐字节比对。
func sseFrameData(t *testing.T, body string, eventType string) string {
	t.Helper()
	for _, block := range strings.Split(body, "\n") {
		line := strings.TrimSpace(block)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if gjson.Get(data, "type").String() == eventType {
			return data
		}
	}
	t.Fatalf("未找到 %s 帧，body=%s", eventType, body)
	return ""
}

// pushCacheDedupeStream 按 message_start -> message_delta 走一遍流式入口。
func pushCacheDedupeStream(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, startFrame string, deltaFrame string) {
	t.Helper()
	require.Nil(t, HandleStreamResponseData(c, info, claudeInfo, startFrame))
	require.Nil(t, HandleStreamResponseData(c, info, claudeInfo, deltaFrame))
}

// ---------------------------------------------------------------------------
// 开关关闭：默认行为逐字节不变
// ---------------------------------------------------------------------------

func TestClaudeCacheScopeOffKeepsNativeFramesByteIdentical(t *testing.T) {
	for _, scope := range []string{"", "0", "false"} {
		t.Run("scope="+scope, func(t *testing.T) {
			// 空值以外的未知值同样不判重（未知值另外记日志），两者都必须一帧不改。
			c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, scope, types.RelayFormatClaude)
			startFrame := inclusiveMessageStartFrame(cacheDedupeRealContext, cacheDedupeCacheRead, 0)
			deltaFrame := inclusiveMessageDeltaFrame(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

			pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
			HandleStreamFinalResponse(c, info, claudeInfo)

			assert.Equal(t, startFrame, sseFrameData(t, rec.Body.String(), "message_start"),
				"开关关闭时 message_start 必须原样下发")
			assert.Equal(t, deltaFrame, sseFrameData(t, rec.Body.String(), "message_delta"),
				"开关关闭时 message_delta 必须原样下发")
			// 内部 usage 也保持既有口径，计费不变。
			assert.Equal(t, cacheDedupeRealContext, claudeInfo.Usage.PromptTokens)
			assert.Equal(t, cacheDedupeCacheRead, claudeInfo.Usage.PromptTokensDetails.CachedTokens)
			assert.False(t, claudeInfo.Usage.ClaudeUsageCacheDeduped, "未判重时不得给计费层打标记")
		})
	}
}

func TestClaudeCacheScopeOffNonStreamBodyUnchanged(t *testing.T) {
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, "", types.RelayFormatClaude)
	body := inclusiveNonStreamBody(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))
	assert.Equal(t, body, rec.Body.String(), "开关关闭时非流式响应体必须逐字节不变")
	assert.Equal(t, cacheDedupeRealContext, claudeInfo.Usage.PromptTokens)
}

// ---------------------------------------------------------------------------
// cache_read 声明：只扣缓存命中
// ---------------------------------------------------------------------------

func TestClaudeCacheScopeReadNormalizesNativeStreamFrames(t *testing.T) {
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	startFrame := inclusiveMessageStartFrame(cacheDedupeRealContext, cacheDedupeCacheRead, 0)
	deltaFrame := inclusiveMessageDeltaFrame(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	// 客户端读到的两帧都必须是归一化后的 input，否则 Anthropic 侧仍然看到翻倍上下文。
	assert.EqualValues(t, cacheDedupeNewInput,
		gjson.Get(sseFrameData(t, rec.Body.String(), "message_start"), "message.usage.input_tokens").Int())
	delta := sseFrameData(t, rec.Body.String(), "message_delta")
	assert.EqualValues(t, cacheDedupeNewInput, gjson.Get(delta, "usage.input_tokens").Int(),
		"message_delta 的 input_tokens 必须与计费基数同源")
	assert.EqualValues(t, cacheDedupeCacheRead, gjson.Get(delta, "usage.cache_read_input_tokens").Int(),
		"cache_read 原值保留，扣掉的量不能让客户端丢信息")
	assert.EqualValues(t, 100, gjson.Get(delta, "usage.output_tokens").Int())

	require.NotNil(t, claudeInfo.Usage)
	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens)
	assert.Equal(t, 1100, claudeInfo.Usage.TotalTokens, "total 跟着 input 一起减")
	assert.Equal(t, "anthropic", claudeInfo.Usage.UsageSemantic)

	// 网关侧审计记录：本笔确实扣了缓存。
	assert.Equal(t, cacheDedupeCacheRead,
		c.GetInt(claudeUsageCacheDedupedKey), "判重扣减的 token 数要能被日志侧取到")
	assert.True(t, claudeInfo.Usage.ClaudeUsageCacheDeduped,
		"扣减必须通知计费层，否则 text_quota 的 OpenRouter+Claude 分支会对同一笔缓存二次扣减")
}

func TestClaudeCacheScopeReadDoesNotDeductCacheCreation(t *testing.T) {
	// 上游只把 cache_read 折进 input 时，cache_creation 仍是 input 之外的独立计费段；
	// 一起扣会把真实新输入算少。
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	startFrame := inclusiveMessageStartFrame(cacheDedupeRealContext, cacheDedupeCacheRead, 800)
	deltaFrame := inclusiveMessageDeltaFrame(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 800)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens)
	assert.Equal(t, 800, claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	assert.EqualValues(t, cacheDedupeNewInput,
		gjson.Get(sseFrameData(t, rec.Body.String(), "message_delta"), "usage.input_tokens").Int())
}

func TestClaudeCacheScopeReadAndCreationDeductsBoth(t *testing.T) {
	c, _, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheReadAndCreation, types.RelayFormatClaude)
	// input 6800 = 新内容 1000 + 缓存命中 5000 + 缓存写入 800
	startFrame := inclusiveMessageStartFrame(6800, cacheDedupeCacheRead, 800)
	deltaFrame := inclusiveMessageDeltaFrame(6800, 100, cacheDedupeCacheRead, 800)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens)
	assert.Equal(t, 1100, claudeInfo.Usage.TotalTokens)
	assert.Equal(t, cacheDedupeCacheRead+800, c.GetInt(claudeUsageCacheDedupedKey))
}

func TestClaudeCacheScopeClampedToZeroIsWrittenToClient(t *testing.T) {
	// 上游自相矛盾（input 比 cache 还小）时钳到 0，并且 0 也要写进对客帧，
	// 不能因为「值不大于 0 就跳过」把翻倍的原值留给客户端。
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	startFrame := inclusiveMessageStartFrame(3000, cacheDedupeCacheRead, 0)
	deltaFrame := inclusiveMessageDeltaFrame(3000, 100, cacheDedupeCacheRead, 0)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, 0, claudeInfo.Usage.PromptTokens)
	delta := sseFrameData(t, rec.Body.String(), "message_delta")
	require.True(t, gjson.Get(delta, "usage.input_tokens").Exists())
	assert.EqualValues(t, 0, gjson.Get(delta, "usage.input_tokens").Int())
	assert.EqualValues(t, 100, claudeInfo.Usage.TotalTokens)
}

func TestClaudeCacheScopeDeltaWithoutInputKeepsNormalizedStart(t *testing.T) {
	// message_delta 不再报 input 时，沿用 message_start 已归一化的值，
	// 也不能把缓存重复扣第二次。
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	startFrame := inclusiveMessageStartFrame(cacheDedupeRealContext, cacheDedupeCacheRead, 0)
	deltaFrame := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":100}}`

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens,
		"不得对同一笔缓存二次扣减")
	assert.Equal(t, 1100, claudeInfo.Usage.TotalTokens)
	// 缺字段的帧仍按既有行为补写归一化后的 input。
	assert.EqualValues(t, cacheDedupeNewInput,
		gjson.Get(sseFrameData(t, rec.Body.String(), "message_delta"), "usage.input_tokens").Int())
}

func TestClaudeCacheScopeColdStartWithoutCacheUnchanged(t *testing.T) {
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	startFrame := inclusiveMessageStartFrame(cacheDedupeRealContext, 0, 0)
	deltaFrame := inclusiveMessageDeltaFrame(cacheDedupeRealContext, 100, 0, 0)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, cacheDedupeRealContext, claudeInfo.Usage.PromptTokens)
	assert.Equal(t, 0, c.GetInt(claudeUsageCacheDedupedKey))
	assert.Equal(t, deltaFrame, sseFrameData(t, rec.Body.String(), "message_delta"),
		"没有缓存段时没有可扣的量，帧内容必须原样")
}

func TestClaudeCacheScopePassThroughKeepsClientPayload(t *testing.T) {
	// 透传语义优先于判重：声明透传的渠道不改写对客 payload，
	// 但网关侧计费基数仍然按声明判重（这条边界必须有钉子，
	// 否则改成「透传也照扣」会让用户看不到上游原值）。
	origin := model_setting.GetGlobalSettings().PassThroughRequestEnabled
	t.Cleanup(func() {
		model_setting.GetGlobalSettings().PassThroughRequestEnabled = origin
	})
	model_setting.GetGlobalSettings().PassThroughRequestEnabled = false

	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	info.ChannelSetting.PassThroughBodyEnabled = true
	startFrame := inclusiveMessageStartFrame(cacheDedupeRealContext, cacheDedupeCacheRead, 0)
	deltaFrame := inclusiveMessageDeltaFrame(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, startFrame, sseFrameData(t, rec.Body.String(), "message_start"),
		"透传渠道不得改写上游帧")
	assert.Equal(t, deltaFrame, sseFrameData(t, rec.Body.String(), "message_delta"))
	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens,
		"透传只保留对客 payload，计费基数仍按声明判重")
}

// ---------------------------------------------------------------------------
// 非流式两条出口
// ---------------------------------------------------------------------------

func inclusiveNonStreamBody(input, output, cacheRead, cacheCreation int) string {
	return fmt.Sprintf(
		`{"id":"msg_cache_dedupe","type":"message","role":"assistant","model":%q,`+
			`"content":[{"type":"text","text":"hello"}],`+
			`"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,`+
			`"cache_creation_input_tokens":%d},"stop_reason":"end_turn"}`,
		cacheDedupeModel, input, output, cacheRead, cacheCreation)
}

func TestClaudeCacheScopeNonStreamRewritesClaudeBody(t *testing.T) {
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	body := inclusiveNonStreamBody(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	out := rec.Body.String()
	assert.EqualValues(t, cacheDedupeNewInput, gjson.Get(out, "usage.input_tokens").Int(),
		"原生 Claude 客户端必须看到与计费同源的 input_tokens")
	assert.EqualValues(t, cacheDedupeCacheRead, gjson.Get(out, "usage.cache_read_input_tokens").Int())
	assert.EqualValues(t, 100, gjson.Get(out, "usage.output_tokens").Int())
	assert.Equal(t, "end_turn", gjson.Get(out, "stop_reason").String(), "其余字段不动")
	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens)
	assert.Equal(t, 1100, claudeInfo.Usage.TotalTokens)
	assert.True(t, claudeInfo.Usage.ClaudeUsageCacheDeduped, "非流式同样要通知计费层已判重")
}

func TestClaudeCacheScopeNonStreamDoesNotInventFields(t *testing.T) {
	// 上游 body 里没有 input_tokens 键时不能凭空造一个，响应结构必须保持上游形状。
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4","content":[],"usage":{"output_tokens":100}}`

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	assert.False(t, gjson.Get(rec.Body.String(), "usage.input_tokens").Exists(),
		"上游未上报的字段不得由判重逻辑新增")
	assert.Equal(t, 0, claudeInfo.Usage.PromptTokens)
}

func TestClaudeCacheScopeNonStreamRewritesTotalTokensWhenPresent(t *testing.T) {
	// 少数上游在 Claude 形状的响应体里额外回报 usage.total_tokens。只改
	// input_tokens 会让客户端看到「input 已扣、total 仍是含缓存的旧口径」，
	// 因此该键存在时一起归一化；不存在时不新增（见 DoesNotInventFields）。
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4","content":[],` +
		`"usage":{"input_tokens":6000,"output_tokens":100,"cache_read_input_tokens":5000,"total_tokens":6100}}`

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	out := rec.Body.String()
	assert.EqualValues(t, cacheDedupeNewInput, gjson.Get(out, "usage.input_tokens").Int())
	assert.EqualValues(t, 1100, gjson.Get(out, "usage.total_tokens").Int(),
		"total_tokens 必须跟着 input 一起归一化")
	assert.EqualValues(t, cacheDedupeCacheRead, gjson.Get(out, "usage.cache_read_input_tokens").Int())
	assert.Equal(t, 1100, claudeInfo.Usage.TotalTokens, "对客 total 与网关记录同值")
}

func TestClaudeCacheScopeNonStreamOpenAIUsageKeepsWholePrompt(t *testing.T) {
	c, rec, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatOpenAI)
	body := inclusiveNonStreamBody(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	out := rec.Body.String()
	// 归一化后 input=1000，OpenAI 语义再加一次 cache_read=5000，正好等于真实上下文。
	assert.EqualValues(t, cacheDedupeRealContext, gjson.Get(out, "usage.prompt_tokens").Int(),
		"对客 prompt_tokens 必须等于真实上下文，而不是翻倍的 11000")
	assert.EqualValues(t, cacheDedupeCacheRead, gjson.Get(out, "usage.prompt_tokens_details.cached_tokens").Int())
	assert.EqualValues(t, 100, gjson.Get(out, "usage.completion_tokens").Int())
	assert.EqualValues(t, cacheDedupeRealContext+100, gjson.Get(out, "usage.total_tokens").Int())
}

func TestClaudeCacheScopeCompliantUpstreamOpenAIPrompt(t *testing.T) {
	// 守规范上游（input 不含 cache）在开关关闭时转换结果即真实上下文；
	// 同一份 payload 若误开开关，input 会被多扣一次 —— 用例把「不能误开」
	// 的代价钉死，防止后来者把判重改成无条件。
	compliantStart := inclusiveMessageStartFrame(cacheDedupeNewInput, cacheDedupeCacheRead, 0)
	compliantDelta := inclusiveMessageDeltaFrame(cacheDedupeNewInput, 100, cacheDedupeCacheRead, 0)

	cOff, recOff, infoOff, claudeOff := newClaudeCacheScopeInfo(t, "", types.RelayFormatOpenAI)
	pushCacheDedupeStream(t, cOff, infoOff, claudeOff, compliantStart, compliantDelta)
	HandleStreamFinalResponse(cOff, infoOff, claudeOff)
	openAI := buildOpenAIStyleUsageFromClaudeUsage(claudeOff.Usage)
	assert.Equal(t, cacheDedupeRealContext, openAI.PromptTokens)
	assert.Contains(t, recOff.Body.String(), fmt.Sprintf(`"prompt_tokens":%d`, cacheDedupeRealContext))

	// 同一份上游 payload 开开关：说明误开的后果是少算 5000，而不是「更准」。
	cOn, _, infoOn, claudeOn := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatOpenAI)
	pushCacheDedupeStream(t, cOn, infoOn, claudeOn, compliantStart, compliantDelta)
	HandleStreamFinalResponse(cOn, infoOn, claudeOn)
	assert.Equal(t, 0, claudeOn.Usage.PromptTokens, "守规范上游被误开开关会扣成 0")
}

// ---------------------------------------------------------------------------
// 单元层：扣减量与钳位
// ---------------------------------------------------------------------------

func TestClaudeUsageCacheDedupeApply(t *testing.T) {
	settings := dto.ChannelOtherSettings{ClaudeUsageCacheScope: dto.ClaudeUsageCacheScopeCacheReadAndCreation}
	usage := &dto.Usage{
		PromptTokens:     6800,
		CompletionTokens: 100,
		TotalTokens:      6900,
		UsageSemantic:    "anthropic",
	}
	usage.PromptTokensDetails.CachedTokens = cacheDedupeCacheRead
	usage.PromptTokensDetails.CachedCreationTokens = 800

	removed := newClaudeUsageCacheDedupe(&settings).apply(usage)
	assert.Equal(t, cacheDedupeCacheRead+800, removed)
	assert.Equal(t, cacheDedupeNewInput, usage.PromptTokens)
	assert.Equal(t, 1100, usage.TotalTokens)
	assert.Equal(t, cacheDedupeCacheRead, usage.PromptTokensDetails.CachedTokens,
		"缓存字段本身不能被改动，它决定 other.cache_ratio 与 tiered cr 变量")
}

func TestClaudeUsageCacheDedupeInactive(t *testing.T) {
	usage := &dto.Usage{PromptTokens: cacheDedupeRealContext, TotalTokens: 6100}
	usage.PromptTokensDetails.CachedTokens = cacheDedupeCacheRead

	assert.False(t, newClaudeUsageCacheDedupe(nil).active())
	assert.False(t, newClaudeUsageCacheDedupe(&dto.ChannelOtherSettings{}).active())
	// 未知声明不参与扣减。
	assert.False(t, newClaudeUsageCacheDedupe(&dto.ChannelOtherSettings{ClaudeUsageCacheScope: "both"}).active())
	assert.Equal(t, 0, newClaudeUsageCacheDedupe(&dto.ChannelOtherSettings{}).apply(usage))
	assert.Equal(t, cacheDedupeRealContext, usage.PromptTokens)
}

func TestClaudeUsageCacheDedupeUsesSplitFallback(t *testing.T) {
	// 上游只报 5m/1h 拆分、不报聚合 cache_creation 时，按拆分之和扣。
	settings := dto.ChannelOtherSettings{ClaudeUsageCacheScope: dto.ClaudeUsageCacheScopeCacheReadAndCreation}
	usage := &dto.Usage{PromptTokens: 8000, TotalTokens: 8100, UsageSemantic: "anthropic"}
	usage.PromptTokensDetails.CachedTokens = 5000
	usage.ClaudeCacheCreation5mTokens = 2000
	usage.ClaudeCacheCreation1hTokens = 1000

	removed := newClaudeUsageCacheDedupe(&settings).apply(usage)
	assert.Equal(t, 8000, removed)
	assert.Equal(t, 0, usage.PromptTokens)
	assert.Equal(t, 100, usage.TotalTokens)
}

// ---------------------------------------------------------------------------
// 观测：只举证不扣减
// ---------------------------------------------------------------------------

func TestClassifyClaudeCacheShape(t *testing.T) {
	cases := []struct {
		name          string
		input         int
		cacheRead     int
		cacheCreation int
		estimate      int
		expected      string
	}{
		{
			name:  "生产 217 实测形态",
			input: 321322, cacheRead: 320512, estimate: 321000,
			expected: claudeCacheShapeSuspect,
		},
		{
			name:  "守规范全缓存（magpie 形态）",
			input: 400, cacheRead: 320512, estimate: 321000,
			expected: claudeCacheShapeNone,
		},
		{
			name:  "没有缓存段",
			input: 5000, cacheRead: 0, estimate: 5000,
			expected: claudeCacheShapeNone,
		},
		{
			name:  "无估算锚点",
			input: 6000, cacheRead: 5000, estimate: 0,
			expected: claudeCacheShapeInconclusive,
		},
		{
			name:  "估算与上报之和吻合（守规范）",
			input: 1000, cacheRead: 5000, estimate: 6000,
			expected: claudeCacheShapeNone,
		},
		{
			// 误判风险必须显式钉住：合规上游若「新输入不少于缓存」且估算偏低
			// 一半以上，形状与已折入无法区分 —— 这是自动判重只能举证、
			// 不能自动扣减的依据。
			name:  "合规上游但估算偏低（假阳性风险）",
			input: 60000, cacheRead: 50000, estimate: 60000,
			expected: claudeCacheShapeSuspect,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, classifyClaudeCacheShape(tc.input, tc.cacheRead, tc.cacheCreation, tc.estimate))
		})
	}
}

func TestClaudeCacheShapeAuditRecordsObservation(t *testing.T) {
	// 开关关闭时也要留证据：日志行要能回答「这笔像不像已折入」，
	// 但不改任何数字。
	c, _, info, claudeInfo := newClaudeCacheScopeInfo(t, "", types.RelayFormatClaude)
	info.SetEstimatePromptTokens(321000)
	startFrame := inclusiveMessageStartFrame(321322, 320512, 0)
	deltaFrame := inclusiveMessageDeltaFrame(321322, 100, 320512, 0)

	pushCacheDedupeStream(t, c, info, claudeInfo, startFrame, deltaFrame)
	HandleStreamFinalResponse(c, info, claudeInfo)

	assert.Equal(t, 321322, claudeInfo.Usage.PromptTokens, "举证不改数")
	assert.Equal(t, claudeCacheShapeSuspect, c.GetString(claudeCacheShapeKey))
	assert.Equal(t, claudeCacheShapeActionSuspect, c.GetString(claudeCacheShapeActionKey))
	assert.Equal(t, 0, c.GetInt(claudeUsageCacheDedupedKey), "未声明时实际扣减量必须为 0")
}

func TestClaudeCacheShapeAuditMarksDedupedRequests(t *testing.T) {
	c, _, info, claudeInfo := newClaudeCacheScopeInfo(t, dto.ClaudeUsageCacheScopeCacheRead, types.RelayFormatClaude)
	info.SetEstimatePromptTokens(cacheDedupeRealContext)
	body := inclusiveNonStreamBody(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	assert.Equal(t, claudeCacheShapeSuspect, c.GetString(claudeCacheShapeKey))
	assert.Equal(t, claudeCacheShapeActionDeduped, c.GetString(claudeCacheShapeActionKey))
	assert.Equal(t, cacheDedupeCacheRead, c.GetInt(claudeUsageCacheDedupedKey))
}

func TestClaudeCacheShapeAuditNoneForCompliantChannel(t *testing.T) {
	c, _, info, claudeInfo := newClaudeCacheScopeInfo(t, "", types.RelayFormatClaude)
	info.SetEstimatePromptTokens(cacheDedupeRealContext)
	body := inclusiveNonStreamBody(cacheDedupeNewInput, 100, cacheDedupeCacheRead, 0)

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	assert.Equal(t, cacheDedupeNewInput, claudeInfo.Usage.PromptTokens)
	assert.Empty(t, c.GetString(claudeCacheShapeKey), "形状正常且未声明时不写取证字段")
	assert.Empty(t, c.GetString(claudeCacheScopeSourceKey))
	assert.Equal(t, 0, c.GetInt(claudeUsageCacheDedupedKey))
}

func TestClaudeCacheScopeUnknownIsReported(t *testing.T) {
	// 坏值不能静默当作「未开启」：既要不改数，也要留下可查的证据。
	c, _, info, claudeInfo := newClaudeCacheScopeInfo(t, "all", types.RelayFormatClaude)
	info.SetEstimatePromptTokens(cacheDedupeRealContext)
	body := inclusiveNonStreamBody(cacheDedupeRealContext, 100, cacheDedupeCacheRead, 0)

	require.Nil(t, HandleClaudeResponseData(c, info, claudeInfo, nil, []byte(body)))

	assert.Equal(t, cacheDedupeRealContext, claudeInfo.Usage.PromptTokens)
	assert.Equal(t, claudeCacheScopeSourceUnknown, c.GetString(claudeCacheScopeSourceKey))
}
