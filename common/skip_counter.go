package common

import (
	"fmt"
	"os"
	"sync/atomic"
)

// testSkipCount 统计本次进程内测试跳过的用例数。许多三库语义用例在缺少
// NEW_API_TEST_MYSQL_DSN / NEW_API_POSTGRES_TEST_DSN 时 Skip：CI 不带 -v 时
// 它们在日志里完全不可见，门禁看起来全绿，实际一行没跑。
var testSkipCount atomic.Int64

const EnvTestSkipCountFile = "NEW_API_TEST_SKIP_COUNT_FILE"

// RecordTestSkip 由 TestMain 的 defer 在进程退出前调用，把跳过数写到脚本
// 指定的文件；非测试进程不设置该环境变量，这里什么都不做。
func RecordTestSkip() {
	if testSkipCount.Load() == 0 {
		return
	}
	path := os.Getenv(EnvTestSkipCountFile)
	if path == "" {
		return
	}
	// 追加而不是覆盖：一次 go test 调用会为每个包起独立进程，多个包的跳过数
	// 必须累加到同一个文件，脚本按行求和。单行写入远小于 PIPE_BUF，并发追加
	// 不会互相截断。
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(fmt.Sprintf("%d\n", testSkipCount.Load()))
}

// CountTestSkip 供 TestMain 里的跳转辅助函数调用。
func CountTestSkip() {
	testSkipCount.Add(1)
}
