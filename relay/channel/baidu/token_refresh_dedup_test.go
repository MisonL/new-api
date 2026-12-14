package baidu

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 过期窗口内每个请求都会尝试后台刷新：没有去重时 N 个并发请求向第三方
// 打 N 次刷新。回归点：旧实现无条件起 goroutine。
func TestStartBaiduTokenRefreshDeduplicatesInFlight(t *testing.T) {
	const apiKey = "dedup-test-key"
	baiduTokenRefreshing.Delete(apiKey)
	t.Cleanup(func() { baiduTokenRefreshing.Delete(apiKey) })

	var runs atomic.Int32
	release := make(chan struct{})
	refresh := func() {
		runs.Add(1)
		<-release
	}

	var wg sync.WaitGroup
	for index := 0; index < 16; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			startBaiduTokenRefresh(apiKey, refresh)
		}()
	}
	wg.Wait()

	// 第一个调度开始执行后才允许其它调度返回；此时只允许一次刷新在途。
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, busy := baiduTokenRefreshing.Load(apiKey); !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	require.EqualValues(t, 1, runs.Load(), "并发刷新必须合并为一次")

	// 刷新完成后可以再次调度。
	done := make(chan struct{})
	startBaiduTokenRefresh(apiKey, func() { close(done) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("刷新完成后必须允许再次调度")
	}
}

// 缓存未命中的冷启动同样必须单飞：N 个并发请求只发一次授权请求。
func TestFetchBaiduAccessTokenColdDeduplicates(t *testing.T) {
	const apiKey = "cold-dedup-key"
	baiduTokenColdInit.Delete(apiKey)
	t.Cleanup(func() { baiduTokenColdInit.Delete(apiKey) })

	previousFetch := baiduColdFetch
	t.Cleanup(func() { baiduColdFetch = previousFetch })

	var calls atomic.Int32
	release := make(chan struct{})
	baiduColdFetch = func(string) (*BaiduAccessToken, error) {
		calls.Add(1)
		<-release
		return &BaiduAccessToken{AccessToken: "cold-token", ExpiresIn: 3600}, nil
	}

	const workers = 16
	results := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = fetchBaiduAccessTokenCold(apiKey)
		}(i)
	}
	// 等第一个取 token 的协程进入抓取，再放行。
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	require.EqualValues(t, 1, calls.Load(), "并发冷启动只允许一次授权请求")
	for i := 0; i < workers; i++ {
		require.NoError(t, errs[i])
		require.Equal(t, "cold-token", results[i])
	}
}
