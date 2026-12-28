//go:build unix

package common

import (
	"bytes"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// processCPUSeconds 返回本进程已消耗的 CPU 时间（用户 + 系统）。复杂度断言用 CPU 时间
// 而不是墙钟：并发负载能把墙钟拉长几十倍，墙钟阈值要么松到挡不住回归、要么紧到误报。
func processCPUSeconds(t *testing.T) float64 {
	t.Helper()
	var usage syscall.Rusage
	require.NoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	user := float64(usage.Utime.Sec) + float64(usage.Utime.Usec)/1e6
	system := float64(usage.Stime.Sec) + float64(usage.Stime.Usec)/1e6
	return user + system
}

// 触发扫描必须线性：feed 每命中一个触发字节只前进 1 字节再重扫，所以 NUL 只能在
// 「第一个反斜杠之前」的前缀里找。第二次 IndexByte 若扫完整个剩余块（第 15 轮的写法），
// 稠密转义 body 会变成每个 32 KiB 块内二次方：同尺寸实测 CPU 约 1.1 秒，比
// bytes.IndexAny 慢近 90 倍，而预扫描在每个 application/json 中继请求上都要跑。
func TestScanJSONBodyForNLUIsLinearForDenseEscapes(t *testing.T) {
	pair := []byte{'\\', 'a'}
	const size = 8 << 20
	body := bytes.Repeat(pair, size/len(pair))

	start := processCPUSeconds(t)
	containsNUL, rawNULs, err := scanJSONBodyForNUL(bytes.NewReader(body), int64(len(body)))
	elapsed := processCPUSeconds(t) - start

	require.NoError(t, err)
	require.False(t, containsNUL)
	require.Equal(t, int64(0), rawNULs)
	t.Logf("8 MiB 交替反斜杠预扫描 CPU %.1fms", elapsed*1000)
	require.Less(t, elapsed, 0.5,
		"8 MiB 稠密转义 body 的预扫描 CPU 应在线性范围（实测约 120ms），块内二次方的写法实测 2.3 秒")
}
