package common

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRecordTestSkipWritesCountForScript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "skips")
	previous := os.Getenv(EnvTestSkipCountFile)
	t.Cleanup(func() {
		_ = os.Setenv(EnvTestSkipCountFile, previous)
		testSkipCount.Store(0)
	})
	require.NoError(t, os.Setenv(EnvTestSkipCountFile, path))

	CountTestSkip()
	CountTestSkip()
	RecordTestSkip()

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "2\n", string(data))
}

// 一次 go test 会为每个包起独立进程，多个包各自 RecordTestSkip；文件必须
// 追加而不是覆盖，否则最后退出的包会把前面的跳过数抹掉。
func TestRecordTestSkipAppendsAcrossProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "skips")
	previous := os.Getenv(EnvTestSkipCountFile)
	t.Cleanup(func() {
		_ = os.Setenv(EnvTestSkipCountFile, previous)
		testSkipCount.Store(0)
	})
	require.NoError(t, os.Setenv(EnvTestSkipCountFile, path))

	CountTestSkip()
	RecordTestSkip()
	// 模拟另一个包的进程：独立计数、同一个文件。
	testSkipCount.Store(0)
	CountTestSkip()
	CountTestSkip()
	RecordTestSkip()

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "1\n2\n", string(data))
}
