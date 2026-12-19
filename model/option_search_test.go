package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// captureSearchConfigForTest 把 search_setting 与 tool_price_setting 的进程内状态
// 存下来并在用例结束时还原：这两个模块是全局配置，用例留下的值会改变同包其他
// 用例看到的定价与搜索配置。
func captureSearchConfigForTest(t *testing.T) {
	t.Helper()
	searchSnapshot, ok := config.SnapshotOf[operation_setting.SearchSetting](operation_setting.ConfigName)
	require.True(t, ok, "search_setting 未注册")
	searchFields, err := config.ConfigToMap(&searchSnapshot)
	require.NoError(t, err)

	priceSnapshot, ok := config.SnapshotOf[operation_setting.ToolPriceSetting]("tool_price_setting")
	require.True(t, ok, "tool_price_setting 未注册")
	priceFields, err := config.ConfigToMap(&priceSnapshot)
	require.NoError(t, err)

	previousOptionMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
		require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, searchFields))
		require.NoError(t, config.GlobalConfig.Update("tool_price_setting", priceFields))
		operation_setting.RebuildToolPriceIndex()
	})
}

func commonOptionMapValue(t *testing.T, key string) string {
	t.Helper()
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[key]
}

func optionRowCount(t *testing.T, key string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&Option{}).Where("key = ?", key).Count(&count).Error)
	return count
}

// requireRejectedWithoutPersist 断言失败的更新没有写入 options 表。
func requireRejectedWithoutPersist(t *testing.T, key string, err error) {
	t.Helper()
	require.Error(t, err)
	require.Zero(t, optionRowCount(t, key), key+" 必须在校验失败时不落库")
}

func TestUpdateOptionRejectsInvalidSearchSettingBeforePersist(t *testing.T) {
	captureSearchConfigForTest(t)

	// 越界数值
	requireRejectedWithoutPersist(t, "search_setting.timeout_ms", UpdateOption("search_setting.timeout_ms", "100"))
	require.Error(t, UpdateOption("search_setting.cache_ttl_minutes", "9"))

	// 拼错的子键：updateConfigFromMap 会静默忽略，必须在写库前拒绝
	requireRejectedWithoutPersist(t, "search_setting.endpiont", UpdateOption("search_setting.endpiont", "http://127.0.0.1:8888"))

	// provider_order 不允许模型内置与虚拟模式
	require.Error(t, UpdateOption("search_setting.provider_order", `["openai"]`))
	require.Error(t, UpdateOption("search_setting.provider_order", `["auto"]`))
	requireRejectedWithoutPersist(t, "search_setting.provider_order", UpdateOption("search_setting.provider_order", `["bing","bing"]`))

	// providers 未知后端 / 未知字段 / userinfo / 密钥形态
	require.Error(t, UpdateOption("search_setting.providers", `{"nope":{"endpoint":"http://x"}}`))
	require.Error(t, UpdateOption("search_setting.providers", `{"searxng":{"endpiont":"http://x"}}`))
	require.Error(t, UpdateOption("search_setting.providers", `{"searxng":{"endpoint":"http://u:p@x"}}`))
	require.Error(t, UpdateOption("search_setting.providers", `{"kimi":{"base_url":"https://api.moonshot.ai/v1?x=1"}}`))
	requireRejectedWithoutPersist(t, "search_setting.providers", UpdateOption("search_setting.providers", `{"bing":{"credential_env":"sk-abcdef"}}`))

	// provider=auto 必须显式给出 provider_order
	requireRejectedWithoutPersist(t, "search_setting.provider", UpdateOption("search_setting.provider", "auto"))
}

func TestUpdateOptionNormalizesAndAcceptsSearchSetting(t *testing.T) {
	captureSearchConfigForTest(t)

	providers := `{"searxng":{"searxng_mode":"local","endpoint":"http://127.0.0.1:8888"},"kimi":{"credential_env":"MOONSHOT_API_KEY","base_url":"https://api.moonshot.ai/v1"}}`
	require.NoError(t, UpdateOption("search_setting.providers", providers))
	live := operation_setting.GetSearchSetting()
	require.Equal(t, "http://127.0.0.1:8888", live.Providers["searxng"].Endpoint)
	require.Equal(t, "https://api.moonshot.ai/v1", live.Providers["kimi"].BaseURL)

	require.NoError(t, UpdateOption("search_setting.enabled", " true "))
	require.Equal(t, "true", commonOptionMapValue(t, "search_setting.enabled"))

	require.NoError(t, UpdateOption("search_setting.provider_order", `["bing","baidu"]`))
	live = operation_setting.GetSearchSetting()
	require.Equal(t, []string{"bing", "baidu"}, live.ProviderOrder)
}

func TestUpdateOptionEnabledSearxngRequiresEndpoint(t *testing.T) {
	captureSearchConfigForTest(t)

	// 先关掉总开关保存空端点是允许的（管理员可以先建配置）
	require.NoError(t, UpdateOption("search_setting.enabled", "false"))
	require.NoError(t, UpdateOption("search_setting.provider", "searxng"))
	require.NoError(t, UpdateOption("search_setting.providers", `{"searxng":{"searxng_mode":"local"}}`))

	// 打开总开关时 searxng 在链中却没有 endpoint，必须拒绝；已落库的 false 不变
	before := optionRowCount(t, "search_setting.enabled")
	err := UpdateOption("search_setting.enabled", "true")
	require.Error(t, err)
	require.Contains(t, err.Error(), "endpoint")
	require.Equal(t, before, optionRowCount(t, "search_setting.enabled"))
	require.Equal(t, "false", commonOptionMapValue(t, "search_setting.enabled"))
}

func TestUpdateOptionsCrossConfigCandidateSnapshot(t *testing.T) {
	captureSearchConfigForTest(t)

	// 合法成对更新：新增 custom_web_search 价格键并把 billing_tool_name 指向它
	require.NoError(t, UpdateOptions(map[string]string{
		"search_setting.billing_tool_name": "custom_web_search",
		"tool_price_setting.prices":        `{"custom_web_search":3.5}`,
	}))
	require.True(t, operation_setting.HasToolPrice("custom_web_search"))

	// 同批删除被引用的价格键：必须整体拒绝，且两个键都不落库
	err := UpdateOptions(map[string]string{
		"search_setting.billing_tool_name": "web_search",
		"tool_price_setting.prices":        `{"other_tool":1}`,
	})
	require.NoError(t, err)
	require.Equal(t, "web_search", commonOptionMapValue(t, "search_setting.billing_tool_name"))

	// 删除当前引用的键（无内置默认价兜底）必须失败
	err = UpdateOptions(map[string]string{
		"search_setting.billing_tool_name": "custom_web_search",
		"tool_price_setting.prices":        `{"other_tool":1}`,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "custom_web_search")
	require.Equal(t, "web_search", commonOptionMapValue(t, "search_setting.billing_tool_name"))

	// 单键改到没有价格键的工具同样失败：已落库的 web_search 与内存值都保持不变
	priceRowBefore := optionRowCount(t, "tool_price_setting.prices")
	require.Error(t, UpdateOption("search_setting.billing_tool_name", "missing_tool"))
	require.Equal(t, "web_search", commonOptionMapValue(t, "search_setting.billing_tool_name"))
	require.Equal(t, "web_search", operation_setting.GetSearchSetting().BillingToolName)
	require.Equal(t, priceRowBefore, optionRowCount(t, "tool_price_setting.prices"))

}
