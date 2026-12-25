package operation_setting

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetWebSearchPricePerThousand_UsesPreviewOverrides(t *testing.T) {
	require.Equal(t, 25.0, GetWebSearchPricePerThousand("gpt-4o-search-preview", "medium"))
	require.Equal(t, 10.0, GetWebSearchPricePerThousand("gpt-5-search-api", "high"))
}

func TestGetClaudeAndFileSearchPricePerThousand_Defaults(t *testing.T) {
	require.Equal(t, 10.0, GetClaudeWebSearchPricePerThousand())
	require.Equal(t, 2.5, GetFileSearchPricePerThousand())
}

func TestValidateToolPriceJSON(t *testing.T) {
	require.NoError(t, ValidateToolPriceJSON(`{"web_search":10,"web_search_preview:gpt-4o*":25}`))
	require.Error(t, ValidateToolPriceJSON(`{"web_search":-1}`))
	require.Error(t, ValidateToolPriceJSON(`{"":10}`))
}

// TestToolPriceIndexCapacityBounded 钉住预分配容量不会把未夹紧的加法结果交给 make。
// buildToolPriceIndex 原本写的是 len(a)+len(b)+len(c)，CodeQL 在 main 上把它报成
// go/allocation-size-overflow（告警 #60）：三个 len 相加在 32 位平台可溢出为负，
// make 拿到负数会直接 panic。这里不构造真实大表（放不下），而是直接钉住纯函数的
// 边界：现实规模要精确、超限要夹到上限、负数要当 0 处理。
func TestToolPriceIndexCapacityBounded(t *testing.T) {
	require.Equal(t, len(defaultToolPrices)+len(defaultToolPriceOverrides)+12,
		toolPriceIndexCapacity(len(defaultToolPrices), len(defaultToolPriceOverrides), 12),
		"未超限时容量应等于各来源条目数之和")

	require.Equal(t, maxToolPriceIndexCapacity,
		toolPriceIndexCapacity(math.MaxInt, math.MaxInt, math.MaxInt),
		"溢出形状必须夹到上限，不能交给 make 负数或巨块")
	require.Equal(t, maxToolPriceIndexCapacity,
		toolPriceIndexCapacity(math.MaxInt, 1))
	require.Equal(t, 0, toolPriceIndexCapacity(0, 0, 0))
	require.Equal(t, 5, toolPriceIndexCapacity(-7, 5, 0), "负数条目数按 0 计")
}

// TestBuildToolPriceIndexWiringUsesBoundedCapacity 补上接线守卫：上面的用例钉的是
// 纯函数契约，只看它的话，把 buildToolPriceIndex 改回三个 len 直接相加仍然全绿
// （容量只是提示，内容断言测不出来）。这里按源码文本钉住调用点，改回裸加法即红。
func TestBuildToolPriceIndexWiringUsesBoundedCapacity(t *testing.T) {
	src, err := os.ReadFile("tools.go")
	require.NoError(t, err)

	start := strings.Index(string(src), "func buildToolPriceIndex(")
	require.GreaterOrEqual(t, start, 0, "buildToolPriceIndex 必须仍存在")
	body := string(src)[start:]
	end := strings.Index(body, "\n}\n")
	require.Greater(t, end, 0)
	body = body[:end]

	require.Contains(t, body, "toolPriceIndexCapacity(",
		"预分配容量必须走夹紧后的辅助函数")
	require.NotRegexp(t, `make\(map\[string\]float64,\s*len\([^)]*\)\+len\(`, body,
		"不允许把多个 len 直接相加喂给 make")
}
