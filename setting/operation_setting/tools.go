package operation_setting

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// ---------------------------------------------------------------------------
// Tool call prices ($/1K calls, admin-configurable)
// DB key: tool_price_setting.prices
//
// Key format:
//   - "tool_name"              → default price for all models
//   - "tool_name:model_prefix*" → override for models matching the prefix
//
// Lookup order: longest prefix match → default → hardcoded fallback → 0
// ---------------------------------------------------------------------------

var defaultToolPrices = map[string]float64{
	"web_search":         10.0, // OpenAI web search (all models) / Claude web search
	"web_search_preview": 10.0, // OpenAI web search preview (default: reasoning models)
	"file_search":        2.5,  // OpenAI file search (Responses API)
	"google_search":      14.0, // Gemini Grounding with Google Search
}

var defaultToolPriceOverrides = map[string]float64{
	"web_search_preview:gpt-4o*":       25.0, // non-reasoning models
	"web_search_preview:gpt-4.1*":      25.0,
	"web_search_preview:gpt-4o-mini*":  25.0,
	"web_search_preview:gpt-4.1-mini*": 25.0,
}

// ToolPriceSetting is managed by config.GlobalConfig.Register.
type ToolPriceSetting struct {
	Prices map[string]float64 `json:"prices"`
}

var toolPriceSetting = ToolPriceSetting{
	Prices: func() map[string]float64 {
		m := make(map[string]float64, len(defaultToolPrices)+len(defaultToolPriceOverrides))
		for k, v := range defaultToolPrices {
			m[k] = v
		}
		for k, v := range defaultToolPriceOverrides {
			m[k] = v
		}
		return m
	}(),
}

func init() {
	config.GlobalConfig.Register("tool_price_setting", &toolPriceSetting)
	RebuildToolPriceIndex()
}

// ---------------------------------------------------------------------------
// Precomputed price index (atomic, lock-free on read path)
// ---------------------------------------------------------------------------

type prefixEntry struct {
	prefix string
	price  float64
}

type toolPriceIndex struct {
	defaults map[string]float64
	prefixes map[string][]prefixEntry
}

var currentIndex atomic.Pointer[toolPriceIndex]

func ValidateToolPriceJSON(raw string) error {
	priceMap := make(map[string]float64)
	if err := common.UnmarshalJsonStr(raw, &priceMap); err != nil {
		return fmt.Errorf("工具定价配置格式无效: %w", err)
	}
	for key, price := range priceMap {
		trimmedKey := strings.TrimSpace(key)
		if trimmedKey == "" {
			return fmt.Errorf("工具定价配置包含空 key")
		}
		if math.IsNaN(price) || math.IsInf(price, 0) {
			return fmt.Errorf("工具 %s 的价格不是有限数字", trimmedKey)
		}
		if price < 0 {
			return fmt.Errorf("工具 %s 的价格不能为负数", trimmedKey)
		}
	}
	return nil
}

// RebuildToolPriceIndex rebuilds the lookup index from the current config.
// Called on init and after config updates. Not on the billing hot path.
func RebuildToolPriceIndex() {
	// 在配置管理器读锁内取 prices：这个函数在 Update 返回之后才被调用，此时
	// 另一个并发 Update 可能正在改写包级结构体，直接遍历 map 是数据竞争。
	var prices map[string]float64
	if snapshot, ok := config.SnapshotOf[ToolPriceSetting]("tool_price_setting"); ok {
		prices = snapshot.Prices
	} else {
		prices = toolPriceSetting.Prices
	}

	idx := buildToolPriceIndex(prices)
	currentIndex.Store(idx)
}

// maxToolPriceIndexCapacity 是价格索引预分配容量的上限。三个来源的条目数直接相加
// 在 32 位平台可溢出为负，负数交给 make 会 panic（CodeQL go/allocation-size-overflow
// 告警 #60 报的就是这条加法）。上限远大于任何现实价格表：内置条目是常量表，管理员
// 覆盖价受 ValidateToolPriceJSON 与配置体积约束。
const maxToolPriceIndexCapacity = 1 << 16

// toolPriceIndexCapacity 逐个累加各来源条目数，超过上限就夹到上限，负数按 0 处理。
func toolPriceIndexCapacity(sizes ...int) int {
	total := 0
	for _, n := range sizes {
		if n <= 0 {
			continue
		}
		if n >= maxToolPriceIndexCapacity-total {
			return maxToolPriceIndexCapacity
		}
		total += n
	}
	return total
}

// buildToolPriceIndex 把内置默认价、内置覆盖价与管理员覆盖价合成查询索引。
// 单独抽出以便候选合并快照（尚未写库的新价格表）也能做存在性判定。
func buildToolPriceIndex(prices map[string]float64) *toolPriceIndex {
	merged := make(map[string]float64, toolPriceIndexCapacity(
		len(defaultToolPrices), len(defaultToolPriceOverrides), len(prices)))
	for k, v := range defaultToolPrices {
		merged[k] = v
	}
	for k, v := range defaultToolPriceOverrides {
		merged[k] = v
	}
	for k, v := range prices {
		merged[k] = v
	}

	idx := &toolPriceIndex{
		defaults: make(map[string]float64),
		prefixes: make(map[string][]prefixEntry),
	}

	for key, price := range merged {
		colonIdx := strings.IndexByte(key, ':')
		if colonIdx < 0 {
			idx.defaults[key] = price
			continue
		}
		toolName := key[:colonIdx]
		modelPart := key[colonIdx+1:]
		prefix := strings.TrimSuffix(modelPart, "*")
		idx.prefixes[toolName] = append(idx.prefixes[toolName], prefixEntry{prefix: prefix, price: price})
	}

	for tool := range idx.prefixes {
		entries := idx.prefixes[tool]
		sort.Slice(entries, func(i, j int) bool {
			return len(entries[i].prefix) > len(entries[j].prefix)
		})
		idx.prefixes[tool] = entries
	}

	return idx
}

// GetToolPriceForModel returns the price ($/1K calls) for a tool given a model name.
// Lookup: longest prefix match → tool default → 0.
func GetToolPriceForModel(toolName, modelName string) float64 {
	idx := currentIndex.Load()
	if idx == nil {
		if v, ok := defaultToolPrices[toolName]; ok {
			return v
		}
		return 0
	}

	if entries, ok := idx.prefixes[toolName]; ok && modelName != "" {
		for _, e := range entries {
			if strings.HasPrefix(modelName, e.prefix) {
				return e.price
			}
		}
	}

	if p, ok := idx.defaults[toolName]; ok {
		return p
	}
	return 0
}

// GetToolPrice is a convenience wrapper when no model name is needed.
func GetToolPrice(toolName string) float64 {
	return GetToolPriceForModel(toolName, "")
}

// ResolveToolPriceForModel 返回 (价格, 是否存在)。与 GetToolPriceForModel 不同，
// 它区分「未配置」与「显式配置为 0」：未命中任何前缀键且无默认键时 ok=false，
// 调用方必须显式失败，不得把未配置当免费。
func ResolveToolPriceForModel(toolName, modelName string) (float64, bool) {
	return resolveToolPrice(currentIndex.Load(), toolName, modelName)
}

func resolveToolPrice(idx *toolPriceIndex, toolName, modelName string) (float64, bool) {
	if idx == nil {
		if v, ok := defaultToolPrices[toolName]; ok {
			return v, true
		}
		return 0, false
	}
	if entries, ok := idx.prefixes[toolName]; ok && modelName != "" {
		for _, e := range entries {
			if strings.HasPrefix(modelName, e.prefix) {
				return e.price, true
			}
		}
	}
	if p, ok := idx.defaults[toolName]; ok {
		return p, true
	}
	return 0, false
}

// HasToolPrice 判断工具级键是否存在（默认键或任意 tool:model* 前缀键）。
// 保存 search_setting.billing_tool_name 与候选快照联动校验使用。
func HasToolPrice(toolName string) bool {
	return toolPriceExists(currentIndex.Load(), toolName)
}

func toolPriceExists(idx *toolPriceIndex, toolName string) bool {
	if idx == nil {
		_, ok := defaultToolPrices[toolName]
		return ok
	}
	if _, ok := idx.defaults[toolName]; ok {
		return true
	}
	return len(idx.prefixes[toolName]) > 0
}

// ToolPriceExistsIn 用给定的管理员覆盖价（候选合并快照，尚未写库）判断工具级
// 键是否存在。内置默认价与默认覆盖价按同一规则合入。
func ToolPriceExistsIn(overrides map[string]float64, toolName string) bool {
	return toolPriceExists(buildToolPriceIndex(overrides), toolName)
}

func getWebSearchToolName(modelName string) string {
	if strings.HasSuffix(modelName, "search-preview") {
		return "web_search_preview"
	}
	return "web_search"
}

// GetWebSearchPricePerThousand keeps the legacy billing API stable while
// delegating price resolution to the tool-price index.
// searchContextSize is currently accepted for signature compatibility.
func GetWebSearchPricePerThousand(modelName string, searchContextSize string) float64 {
	_ = searchContextSize
	return GetToolPriceForModel(getWebSearchToolName(modelName), modelName)
}

// GetClaudeWebSearchPricePerThousand preserves the legacy Claude billing API.
func GetClaudeWebSearchPricePerThousand() float64 {
	return GetToolPrice("web_search")
}

// GetFileSearchPricePerThousand preserves the legacy Responses file-search API.
func GetFileSearchPricePerThousand() float64 {
	return GetToolPrice("file_search")
}

// ---------------------------------------------------------------------------
// GPT Image 1 per-call pricing (special: depends on quality + size)
// ---------------------------------------------------------------------------

const (
	GPTImage1Low1024x1024    = 0.011
	GPTImage1Low1024x1536    = 0.016
	GPTImage1Low1536x1024    = 0.016
	GPTImage1Medium1024x1024 = 0.042
	GPTImage1Medium1024x1536 = 0.063
	GPTImage1Medium1536x1024 = 0.063
	GPTImage1High1024x1024   = 0.167
	GPTImage1High1024x1536   = 0.25
	GPTImage1High1536x1024   = 0.25
)

func GetGPTImage1PriceOnceCall(quality string, size string) float64 {
	prices := map[string]map[string]float64{
		"low": {
			"1024x1024": GPTImage1Low1024x1024,
			"1024x1536": GPTImage1Low1024x1536,
			"1536x1024": GPTImage1Low1536x1024,
		},
		"medium": {
			"1024x1024": GPTImage1Medium1024x1024,
			"1024x1536": GPTImage1Medium1024x1536,
			"1536x1024": GPTImage1Medium1536x1024,
		},
		"high": {
			"1024x1024": GPTImage1High1024x1024,
			"1024x1536": GPTImage1High1024x1536,
			"1536x1024": GPTImage1High1536x1024,
		},
	}

	if qualityMap, exists := prices[quality]; exists {
		if price, exists := qualityMap[size]; exists {
			return price
		}
	}

	return GPTImage1High1024x1024
}

// ---------------------------------------------------------------------------
// Gemini audio input pricing (per-million tokens, model-specific)
// ---------------------------------------------------------------------------

const (
	Gemini25FlashPreviewInputAudioPrice     = 1.00
	Gemini25FlashProductionInputAudioPrice  = 1.00
	Gemini25FlashLitePreviewInputAudioPrice = 0.50
	Gemini25FlashNativeAudioInputAudioPrice = 3.00
	Gemini20FlashInputAudioPrice            = 0.70
	GeminiRoboticsER15InputAudioPrice       = 1.00
	Gemini35FlashInputAudioPrice            = 1.50
	Gemini35FlashLiteInputAudioPrice        = 0.30
	Gemini36FlashInputAudioPrice            = 0.75
	Gemini37FlashInputAudioPrice            = 0.75
	Gemini31FlashLiteInputAudioPrice        = 0.50
	GeminiOmniFlashInputAudioPrice          = 1.50
	Gemini31FlashLiveInputAudioPrice        = 3.00
	Gemini35LiveTranslateInputAudioPrice    = 3.50
	Gemini3FlashInputAudioPrice             = 1.00
	GeminiEmbedding2InputAudioPrice         = 6.50
	GeminiRoboticsER16InputAudioPrice       = 2.00
	GeminiRoboticsER2InputAudioPrice        = 2.00
)

func GetGeminiInputAudioPricePerMillionTokens(modelName string) float64 {
	if strings.HasPrefix(modelName, "gemini-2.5-flash-preview-native-audio") {
		return Gemini25FlashNativeAudioInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.5-flash-preview-lite") {
		return Gemini25FlashLitePreviewInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.5-flash-preview") {
		return Gemini25FlashPreviewInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.5-flash") {
		return Gemini25FlashProductionInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.0-flash") {
		return Gemini20FlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-robotics-er-1.5") {
		return GeminiRoboticsER15InputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3-flash") {
		return Gemini3FlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.5-flash-lite") {
		return Gemini35FlashLiteInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.5-flash") {
		return Gemini35FlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.6-flash") {
		return Gemini36FlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.7-flash") {
		return Gemini37FlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.1-flash-lite") {
		return Gemini31FlashLiteInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-omni-flash") {
		return GeminiOmniFlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.1-flash-live") {
		return Gemini31FlashLiveInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-3.5-live-translate") {
		return Gemini35LiveTranslateInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-embedding-2") {
		return GeminiEmbedding2InputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-robotics-er-1.6") {
		return GeminiRoboticsER16InputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-robotics-er-2") {
		return GeminiRoboticsER2InputAudioPrice
	}
	return 0
}
