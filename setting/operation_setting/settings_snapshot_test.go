package operation_setting

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// 管理端保存设置（整体替换）与请求侧快照读取并发时不得构成数据竞争；
// 该用例在 -race 下会报告任何回退到裸切片赋值的实现。
func TestSettingsSnapshotsAreConcurrencySafe(t *testing.T) {
	originalPayMethods := PayMethods2JsonString()
	originalKeywords := AutomaticDisableKeywordsToString()
	t.Cleanup(func() {
		require.NoError(t, UpdatePayMethodsByJsonString(originalPayMethods))
		AutomaticDisableKeywordsFromString(originalKeywords)
	})

	var waitGroup sync.WaitGroup
	stop := make(chan struct{})

	waitGroup.Add(2)
	go func() {
		defer waitGroup.Done()
		for index := 0; ; index++ {
			select {
			case <-stop:
				return
			default:
			}
			require.NoError(t, UpdatePayMethodsByJsonString(fmt.Sprintf(`[{"type":"custom-%d"}]`, index)))
			AutomaticDisableKeywordsFromString(fmt.Sprintf("keyword-%d\nother-%d", index, index))
		}
	}()
	go func() {
		defer waitGroup.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = PayMethods2JsonString()
			_ = ContainsPayMethod("custom-1")
			_ = AutomaticDisableKeywordsToString()
			_ = AutomaticDisableKeywordsSnapshot()
		}
	}()

	// 让两个协程交错执行一段时间后收尾。
	for index := 0; index < 2000; index++ {
		_ = PayMethodsSnapshot()
		_ = AutomaticDisableKeywordsSnapshot()
	}
	close(stop)
	waitGroup.Wait()
}

func TestPayMethodsUpdatePublishesSnapshot(t *testing.T) {
	original := PayMethods2JsonString()
	t.Cleanup(func() { require.NoError(t, UpdatePayMethodsByJsonString(original)) })

	require.NoError(t, UpdatePayMethodsByJsonString(`[{"type":"alipay"},{"type":"wxpay"}]`))
	require.Len(t, PayMethodsSnapshot(), 2)
	require.True(t, ContainsPayMethod("alipay"))
	require.False(t, ContainsPayMethod("stripe"))
	// 快照只读：调用方复制后追加不得改变全局。
	snapshot := PayMethodsSnapshot()
	copied := make([]map[string]string, len(snapshot), len(snapshot)+1)
	copy(copied, snapshot)
	_ = append(copied, map[string]string{"type": "stripe"})
	require.False(t, ContainsPayMethod("stripe"), "追加副本不得写回全局切片")
}

func TestAutomaticDisableKeywordsFromStringReplacesNotAppends(t *testing.T) {
	original := AutomaticDisableKeywordsToString()
	t.Cleanup(func() { AutomaticDisableKeywordsFromString(original) })

	AutomaticDisableKeywordsFromString("alpha\n beta \n\n gamma ")
	require.Equal(t, []string{"alpha", "beta", "gamma"}, AutomaticDisableKeywordsSnapshot())
	require.Equal(t, "alpha\nbeta\ngamma", AutomaticDisableKeywordsToString())

	// 空配置发布为空切片而不是回退到出厂值。
	AutomaticDisableKeywordsFromString("")
	require.Empty(t, AutomaticDisableKeywordsSnapshot())
}
