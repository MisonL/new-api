package common

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAtomicFlagDefaultsAndStore(t *testing.T) {
	flag := NewAtomicFlag(true)
	require.True(t, flag.Load())
	flag.Store(false)
	require.False(t, flag.Load())

	var nilFlag *AtomicFlag
	require.False(t, nilFlag.Load(), "nil 接收者读为关闭，便于测试中省去初始化")
	nilFlag.Store(true)
}

// DataExportEnabled 是管理员可随时通过 option 写修改的进程级开关，请求
// goroutine 同时读取它。裸 bool 全局在这条路径上有数据竞争（-race 可复现，
// 见 docs/reviews/CR-RUNTIME-FLAG-RACES-2026-11-26.md）；改为 AtomicFlag
// 后本用例在 -race 下必须无告警。
func TestDataExportEnabledConcurrentAccessIsRaceFree(t *testing.T) {
	previous := DataExportEnabled.Load()
	t.Cleanup(func() { DataExportEnabled.Store(previous) })

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20000; i++ {
			DataExportEnabled.Store(i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20000; i++ {
			_ = DataExportEnabled.Load()
		}
	}()
	wg.Wait()
}
