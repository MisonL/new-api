// Anthropic 兼容上游 usage 口径的渠道级归一化与取证。
//
// 规范口径（https://docs.anthropic.com/messages#usage）：
// usage.input_tokens 不含 cache_read_input_tokens 与
// cache_creation_input_tokens。网关据此在
// buildOpenAIStyleUsageFromClaudeUsage 与 service/text_quota.go 里再加一次
// 缓存段。个别兼容上游（实测 api.tokenrouter.com 渠道 217）把缓存折进
// input_tokens 又单列 cache，命中时缓存段被计两遍：对客 prompt_tokens 约 2
// 倍，计费基数与 tiered 表达式的 p 变量同时重复计缓存。
//
// 这里的取舍：
//   - 归一化只在上游 usage 入库点做一次（FormatClaudeResponseInfo /
//     HandleClaudeResponseData），计费、日志、OpenAI 转换与原生 Claude
//     对客 payload 四条出口同源，避免「客户端仍看到翻倍值而账单已修正」；
//   - 扣哪几组缓存由渠道显式声明，不按比例猜：核心无法逐请求证明，见
//     classifyClaudeCacheShape 注释；
//   - 未声明时只取证不改数，并把可疑形状写进日志行，供运维决定给哪个渠道
//     开声明。
package claude

import (
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	// 观测键指向 constant，service 侧写日志行时读同一份名字。
	claudeCacheScopeSourceKey  = constant.ClaudeUsageCacheScopeSourceKey
	claudeCacheShapeKey        = constant.ClaudeUsageCacheShapeKey
	claudeCacheShapeActionKey  = constant.ClaudeUsageCacheShapeActionKey
	claudeUsageCacheDedupedKey = constant.ClaudeUsageCacheDedupedTokensKey

	claudeCacheScopeSourceOff      = "off"
	claudeCacheScopeSourceDeclared = "declared"
	claudeCacheScopeSourceUnknown  = "unknown"

	claudeCacheShapeNone         = "none"
	claudeCacheShapeSuspect      = "inclusive_suspected"
	claudeCacheShapeInconclusive = "estimate_missing"

	claudeCacheShapeActionNone             = "none"
	claudeCacheShapeActionDeduped          = "deduped"
	claudeCacheShapeActionSuspect          = "suspected"
	claudeCacheShapeActionDeclaredNoDedupe = "declared_but_not_deduped"
)

// claudeUsageCacheDedupe 是渠道声明解析后的扣减计划。active() 为假时
// 所有出口逐字节保持上游口径。
type claudeUsageCacheDedupe struct {
	scope         string
	cacheRead     bool
	cacheCreation bool
	unknownScope  bool
}

func newClaudeUsageCacheDedupe(settings *dto.ChannelOtherSettings) claudeUsageCacheDedupe {
	if settings == nil {
		return claudeUsageCacheDedupe{}
	}
	if settings.ClaudeUsageCacheScopeUnknown() {
		return claudeUsageCacheDedupe{unknownScope: true}
	}
	scope := settings.GetClaudeUsageCacheScope()
	return claudeUsageCacheDedupe{
		scope:         scope,
		cacheRead:     settings.ClaudeUsageDedupeCacheRead(),
		cacheCreation: settings.ClaudeUsageDedupeCacheCreation(),
	}
}

func (d claudeUsageCacheDedupe) active() bool {
	return d.cacheRead || d.cacheCreation
}

// claudeUsageDedupeFor 从 RelayInfo 取渠道声明。ChannelMeta 缺失（单测、
// 非渠道请求）时等价于「未声明」。
func claudeUsageDedupeFor(info *relaycommon.RelayInfo) claudeUsageCacheDedupe {
	if info == nil || info.ChannelMeta == nil {
		return claudeUsageCacheDedupe{}
	}
	return newClaudeUsageCacheDedupe(&info.ChannelOtherSettings)
}

func (d claudeUsageCacheDedupe) sourceLabel() string {
	switch {
	case d.unknownScope:
		return claudeCacheScopeSourceUnknown
	case d.active():
		return claudeCacheScopeSourceDeclared
	default:
		return claudeCacheScopeSourceOff
	}
}

// overlap 复用 cacheCreationTokensForOpenAIUsage，与「转换回 OpenAI 语义时
// 加回多少缓存」严格同口径：加几次就扣几次，两处不会因 5m/1h 拆分缺失而
// 取到不同的聚合值。
func (d claudeUsageCacheDedupe) overlap(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	overlap := 0
	if d.cacheRead {
		overlap += usage.PromptTokensDetails.CachedTokens
	}
	if d.cacheCreation {
		overlap += cacheCreationTokensForOpenAIUsage(usage)
	}
	return overlap
}

// apply 从 input_tokens 里扣掉声明已折入的缓存段，返回实际扣减量。
// 上游自相矛盾（input 小于缓存段）时钳到 0 并只扣实际可扣的量，
// total_tokens 跟着同一个量减，避免 input 与 total 口径分叉。
func (d claudeUsageCacheDedupe) apply(usage *dto.Usage) int {
	if !d.active() || usage == nil {
		return 0
	}
	overlap := d.overlap(usage)
	if overlap <= 0 {
		return 0
	}
	removed := overlap
	if usage.PromptTokens < overlap {
		removed = usage.PromptTokens
		usage.PromptTokens = 0
	} else {
		usage.PromptTokens -= overlap
	}
	if usage.TotalTokens >= removed {
		usage.TotalTokens -= removed
	}
	return removed
}

// applyClaudeUsageCacheDedupe 在上游 usage 入库点归一化一次，并留下判重前的
// 原值快照。实际扣过量大于 0 时在这笔 usage 上打标记，让 text_quota 的
// OpenRouter+Claude 分支跳过它对 prompt 的同种扣减（两处都扣会把同一笔缓存
// 减两遍）。标记随 usage 走而不是随请求走：选渠循环跨重试复用同一个 RelayInfo。
func applyClaudeUsageCacheDedupe(claudeInfo *ClaudeResponseInfo, dedupe claudeUsageCacheDedupe) {
	observation := snapshotClaudeCacheShape(claudeInfo.Usage)
	observation.deduped = dedupe.apply(claudeInfo.Usage)
	claudeInfo.lastUpstreamUsage = observation
	if observation.deduped > 0 {
		claudeInfo.Usage.ClaudeUsageCacheDeduped = true
	}
}

// claudeCacheShapeObservation 是判重之前的上游原值快照，用于取证。
type claudeCacheShapeObservation struct {
	inputTokens   int
	cacheRead     int
	cacheCreation int
	deduped       int
}

func snapshotClaudeCacheShape(usage *dto.Usage) claudeCacheShapeObservation {
	if usage == nil {
		return claudeCacheShapeObservation{}
	}
	return claudeCacheShapeObservation{
		inputTokens:   usage.PromptTokens,
		cacheRead:     usage.PromptTokensDetails.CachedTokens,
		cacheCreation: cacheCreationTokensForOpenAIUsage(usage),
	}
}

// claudeCacheShapeOvershootPercent 是判定可疑所需的最小超量比例：
// (input + cache) 超出估算 E 的量占缓存段的百分比。
const claudeCacheShapeOvershootPercent = 50

// classifyClaudeCacheShape 用网关自己的 token 估算 E 做锚点判断上游是否可能
// 已把缓存折进 input_tokens。
//
// 按规范口径 input + cache 应约等于真实上下文 P，而 E ≈ P，所以守规范上游的
// 超量 (input + cache - E) 只反映估算误差；已折入的上游该差值约等于 cache。
// 由此可以证明：核心无法逐请求判定。守规范上游若同时满足「新输入不少于缓存」
// 与「估算偏低至少一半」，形状与已折入完全一致（用例
// TestClassifyClaudeCacheShape/合规上游但估算偏低 把这个假阳性钉死）。
// 因此本函数只用于举证，扣减必须由渠道显式声明。
func classifyClaudeCacheShape(input, cacheRead, cacheCreation, estimate int) string {
	cache := cacheRead + cacheCreation
	if cache <= 0 {
		// 没有缓存段，重复计费不存在。
		return claudeCacheShapeNone
	}
	if estimate <= 0 {
		// CountToken 关闭或该模式不估算时没有锚点，不能下结论。
		return claudeCacheShapeInconclusive
	}
	if input < cache {
		// 守规范全缓存请求的典型形状（新输入远小于缓存）。
		return claudeCacheShapeNone
	}
	overshoot := input + cache - estimate
	if overshoot*100 >= cache*claudeCacheShapeOvershootPercent {
		return claudeCacheShapeSuspect
	}
	return claudeCacheShapeNone
}

// claudeCacheShapeWarnInterval 控制同一渠道的可告警间隔，避免长会话渠道刷屏。
var claudeCacheShapeWarnInterval = 10 * time.Minute

// claudeCacheShapeWarnNow 便于用例推进时钟。
var claudeCacheShapeWarnNow = time.Now

var (
	claudeCacheShapeWarnMutex sync.Mutex
	claudeCacheShapeWarnedAt  = map[int]time.Time{}
)

// shouldWarnClaudeCacheShape 每渠道按间隔放行一条日志。
func shouldWarnClaudeCacheShape(channelID int, now time.Time) bool {
	claudeCacheShapeWarnMutex.Lock()
	defer claudeCacheShapeWarnMutex.Unlock()
	if last, ok := claudeCacheShapeWarnedAt[channelID]; ok && now.Sub(last) < claudeCacheShapeWarnInterval {
		return false
	}
	claudeCacheShapeWarnedAt[channelID] = now
	return true
}

// recordClaudeCacheShapeAudit 把上游形状、渠道声明和实际扣减量写到 context，
// 由 service.GenerateTextOtherInfo 落到日志行的 admin_info，供按渠道统计。
// 它不改变任何计费数字。
func recordClaudeCacheShapeAudit(
	c *gin.Context,
	info *relaycommon.RelayInfo,
	obs claudeCacheShapeObservation,
	dedupe claudeUsageCacheDedupe,
) {
	if c == nil {
		return
	}
	estimate := 0
	if info != nil {
		estimate = info.GetEstimatePromptTokens()
	}
	shape := classifyClaudeCacheShape(obs.inputTokens, obs.cacheRead, obs.cacheCreation, estimate)
	source := dedupe.sourceLabel()

	// 未声明 + 形状正常 = 没有任何值得记的东西，不写键，避免给绝大多数
	// Claude 请求的日志行加无意义字段。
	if source == claudeCacheScopeSourceOff && shape == claudeCacheShapeNone {
		return
	}

	action := claudeCacheShapeActionNone
	switch {
	case obs.deduped > 0:
		action = claudeCacheShapeActionDeduped
	case shape == claudeCacheShapeSuspect && dedupe.active():
		// 形状可疑但没有可扣的量（缓存字段缺失或被上游报小）。
		action = claudeCacheShapeActionDeclaredNoDedupe
	case shape == claudeCacheShapeSuspect:
		action = claudeCacheShapeActionSuspect
	}

	c.Set(claudeCacheScopeSourceKey, source)
	c.Set(claudeCacheShapeKey, shape)
	c.Set(claudeCacheShapeActionKey, action)
	c.Set(claudeUsageCacheDedupedKey, obs.deduped)

	// 只在「可疑 + 未声明」时告警，且按渠道限速；数字保持上游原值。
	if shape == claudeCacheShapeSuspect && !dedupe.active() && info != nil {
		if shouldWarnClaudeCacheShape(info.ChannelId, claudeCacheShapeWarnNow()) {
			common.SysError("claude usage cache shape suspected inclusive on channel " +
				strconv.Itoa(info.ChannelId) +
				": input_tokens=" + strconv.Itoa(obs.inputTokens) +
				" cache_read=" + strconv.Itoa(obs.cacheRead) +
				" cache_creation=" + strconv.Itoa(obs.cacheCreation) +
				" estimate=" + strconv.Itoa(estimate) +
				"，若确认上游已把缓存折入 input_tokens，设置 " +
				dto.ClaudeUsageCacheScopeKey + "=" + dto.ClaudeUsageCacheScopeCacheRead +
				" 或 " + dto.ClaudeUsageCacheScopeCacheReadAndCreation)
		}
	}
}

// setClaudeUsageIntIfPresent 改写已存在的数值字段，缺键时不新增，
// 保证判重不会给上游响应体造出没有的字段。
func setClaudeUsageIntIfPresent(data string, path string, value int) string {
	if !gjson.Get(data, path).Exists() {
		return data
	}
	patched, err := sjson.Set(data, path, value)
	if err != nil {
		return data
	}
	return patched
}

// normalizeClaudeNonStreamUsageBody 归一化非流式响应体里客户端可见的用量字段。
// total_tokens 只在上游确实回报了它时才改，否则客户端会看到「input 已扣、
// total 还是含缓存的旧口径」。
func normalizeClaudeNonStreamUsageBody(data string, usage *dto.Usage) string {
	data = setClaudeUsageIntIfPresent(data, "usage.input_tokens", usage.PromptTokens)
	if gjson.Get(data, "usage.total_tokens").Exists() {
		data = setClaudeUsageIntIfPresent(data, "usage.total_tokens", usage.TotalTokens)
	}
	return data
}

// normalizeClaudeMessageStartData 把 message_start 帧里的 input_tokens 改成
// 归一化后的值，让 Anthropic 客户端与网关账单看到同一个数。
func normalizeClaudeMessageStartData(data string, usage *dto.Usage) string {
	data = setClaudeUsageIntIfPresent(data, "message.usage.input_tokens", usage.PromptTokens)
	return setClaudeUsageIntIfPresent(data, "usage.input_tokens", usage.PromptTokens)
}
