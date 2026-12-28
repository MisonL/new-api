//go:build unix && !race

// 本文件在 `-race` 构建下不参与编译（见下面的 race 实测）。第 17 轮的过滤串写的是
// `TestScanJSONBodyForNUL`，而当时的函数名误写成 `...ForNLU...`（NUL 的 U/L 换位），
// 于是 `go test -race ./common` 的 ok 里根本没有这条用例——名字改回来后一跑就红，
// 因为阈值是按非 race 构建的 CPU 时间定的。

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
// 稠密转义 body 会变成每个 32 KiB 块内二次方：本机 8 MiB 交替反斜杠实测前缀界定
// 119ms、整块扫 2313ms（约 19 倍），而预扫描在每个 application/json 中继请求上都要跑。
//
// 上限 0.5s 只在非 race 构建下有意义：同一份正确实现，本机 plain 构建实测 119ms，
// `-race` 构建实测 987ms（instrumentation 把每次内存访问的 CPU 放大约 8 倍）。
// 为 race 单独放宽阈值会把「二次方」和「被 instrumentation 拖慢的线性」混在一起，
// 所以按 unix && !race 排除，而不是把门禁改成挡不住回归的样子。CI 的 race-tests
// 作业（.github/workflows/repo-gates.yml）范围为 ./service ./model ./relay
// ./relay/common ./relay/helper，不含 ./common，这条排除不会降低 CI 覆盖。
func TestScanJSONBodyForNULIsLinearForDenseEscapes(t *testing.T) {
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
