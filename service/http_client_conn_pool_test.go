package service

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

// 共享中继 client 还没初始化时，`NewProxyHttpClient("")` 不得回落到
// `http.DefaultClient`：那个客户端没有连接池配置、没有响应头超时、没有
// SSRF 防护与 UA 口径，等于把一次中继悄悄换成一条完全不受控的出站请求。
// 同一文件的 NewSearchBackendHTTPClient 已经明确「InitHttpClient 之前返回
// 错误，不隐式另建一套客户端」，两处口径必须一致。
func TestNewProxyHttpClientRequiresInitializedSharedClient(t *testing.T) {
	previous := httpClient
	t.Cleanup(func() { httpClient = previous })

	httpClient = nil
	client, err := NewProxyHttpClient("")
	require.Error(t, err, "未初始化时必须显式失败，不能回落到无超时的 http.DefaultClient")
	require.Nil(t, client)

	InitHttpClient()
	client, err = NewProxyHttpClient("")
	require.NoError(t, err)
	require.Same(t, GetHttpClient(), client, "已初始化时应返回共享 client 以复用连接池")
}

// relayTransportOfClient 从构造好的中继客户端里取回底层 *http.Transport。
// 客户端的 Transport 被 defaultUserAgentTransport / ssrfGuardedTransport 包了两层，
// 直接断言类型会假失败，这里按实际的包装顺序剥开。
func relayTransportOfClient(client *http.Client, err error) (*http.Transport, error) {
	if err != nil || client == nil {
		return nil, err
	}
	if ua, ok := client.Transport.(defaultUserAgentTransport); ok {
		guarded, ok := ua.base.(ssrfGuardedTransport)
		if !ok {
			return nil, errors.New("预期的 ssrfGuardedTransport 包装不存在")
		}
		return guarded.base, nil
	}
	if transport, ok := client.Transport.(*http.Transport); ok {
		return transport, nil
	}
	return nil, fmt.Errorf("未预期的 Transport 类型 %T", client.Transport)
}

// withRelayPoolEnv 把连接池相关的配置临时设成用例需要的值，并恢复。
func withRelayPoolEnv(t *testing.T, idleConnTimeout, maxConnsPerHost int, headerTimeout int) {
	t.Helper()
	previousIdle := constant.RelayIdleConnTimeout
	previousMaxConns := constant.RelayMaxConnsPerHost
	previousHeader := constant.RelayResponseHeaderTimeout
	previousMaxIdle := common.RelayMaxIdleConns
	previousMaxIdlePerHost := common.RelayMaxIdleConnsPerHost
	t.Cleanup(func() {
		constant.RelayIdleConnTimeout = previousIdle
		constant.RelayMaxConnsPerHost = previousMaxConns
		constant.RelayResponseHeaderTimeout = previousHeader
		common.RelayMaxIdleConns = previousMaxIdle
		common.RelayMaxIdleConnsPerHost = previousMaxIdlePerHost
	})
	constant.RelayIdleConnTimeout = idleConnTimeout
	constant.RelayMaxConnsPerHost = maxConnsPerHost
	constant.RelayResponseHeaderTimeout = headerTimeout
	common.RelayMaxIdleConns = 500
	common.RelayMaxIdleConnsPerHost = 100
}

// 中继 Transport 必须给空闲连接设上限。不设时 Go 的语义是「永不过期」：
// 上游 keep-alive 连接会一直占着 fd 与读写缓冲，直到进程重启或人工
// ResetProxyClientCache。实测生产入口在 1 分钟窗口内收 38.989MiB、发 46.969MiB，
// 且宿主机 16KB 分配失败计数长期不降，积压的空闲连接是可见的持有者之一。
func TestRelayTransportSetsIdleConnTimeout(t *testing.T) {
	withRelayPoolEnv(t, 90, 0, 300)

	transport := newRelayTransport()
	require.Equal(t, 90*time.Second, transport.IdleConnTimeout,
		"共享中继 Transport 必须限制空闲连接存活时间")
	require.Equal(t, 500, transport.MaxIdleConns)
	require.Equal(t, 100, transport.MaxIdleConnsPerHost)
	require.Zero(t, transport.MaxConnsPerHost, "0 表示不限制在途连接数（保持既有行为）")

	// 0 的语义与 RELAY_RESPONSE_HEADER_TIMEOUT 一致：显式关掉该项，而不是回退一个
	// 悄悄生效的默认值。
	withRelayPoolEnv(t, 0, 0, 0)
	transport = newRelayTransport()
	require.Zero(t, transport.IdleConnTimeout, "显式设为 0 时保持「不设空闲上限」")
	require.Zero(t, transport.ResponseHeaderTimeout)
}

// RELAY_MAX_CONNS_PER_HOST 是限制「同一上游在途连接数」的旋钮，默认 0 不改变现状。
func TestRelayTransportAppliesMaxConnsPerHost(t *testing.T) {
	withRelayPoolEnv(t, 90, 64, 300)
	require.Equal(t, 64, newRelayTransport().MaxConnsPerHost)
}

// 直连与显式代理（http/https、socks5）必须共用同一套连接池与超时口径。
// 今天三处各自复制了一份 http.Transport 字面量，任何一处漏字段都不会有人发现。
func TestRelayDirectAndProxyTransportsSharePoolSettings(t *testing.T) {
	withRelayPoolEnv(t, 90, 32, 300)

	direct := newRelayTransport()

	httpProxy, err := relayTransportOfClient(NewProxyHttpClient("http://127.0.0.1:1"))
	require.NoError(t, err, "构造 http 代理客户端不应拨号，不应失败")
	socks, err := relayTransportOfClient(NewProxyHttpClient("socks5://127.0.0.1:1080"))
	require.NoError(t, err)

	for name, transport := range map[string]*http.Transport{
		"http/https 代理": httpProxy,
		"socks5 代理":     socks,
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, direct.IdleConnTimeout, transport.IdleConnTimeout, "空闲回收必须与直连一致")
			require.Equal(t, direct.ResponseHeaderTimeout, transport.ResponseHeaderTimeout, "响应头超时必须与直连一致")
			require.Equal(t, direct.MaxIdleConns, transport.MaxIdleConns)
			require.Equal(t, direct.MaxIdleConnsPerHost, transport.MaxIdleConnsPerHost)
			require.Equal(t, direct.MaxConnsPerHost, transport.MaxConnsPerHost, "在途上限必须与直连一致")
			require.Positive(t, transport.IdleConnTimeout, "代理 Transport 也不能让空闲连接永不过期")
		})
	}
}

// 行为验证：空闲连接要真的被回收，而不是只有字段配上了。
// 不设 IdleConnTimeout 时这条会一直等不到关闭（Go 的语义是永不过期）。
func TestRelayIdleConnectionsAreReclaimed(t *testing.T) {
	withRelayPoolEnv(t, 1, 0, 300)

	var mu sync.Mutex
	conns := make(map[net.Conn]bool)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		switch state {
		case http.StateNew:
			conns[conn] = true
		case http.StateClosed:
			delete(conns, conn)
		}
	}
	server.Start()
	t.Cleanup(server.Close)

	client := &http.Client{Transport: newRelayTransport()}
	t.Cleanup(client.CloseIdleConnections)

	response, err := client.Get(server.URL)
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, "ok", string(body))

	mu.Lock()
	openAfterRequest := len(conns)
	mu.Unlock()
	require.Equal(t, 1, openAfterRequest, "请求结束后连接应留在空闲池里等待复用")

	// 空闲上限 1 秒；Go 为每个空闲连接单独挂过期定时器，无需等整轮清扫。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		open := len(conns)
		mu.Unlock()
		if open == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.FailNow(t, "空闲连接没有被回收", "IdleConnTimeout=1s 之后仍有 %d 条连接存活", func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(conns)
	}())
}

// 在途上限必须真的能把并发压住（这是「慢连接积压」的直接防线），
// 而默认 0 保持不限制，避免这次改动给现网引入新的排队失败。
// 每个阶段用独立的上游与独立放行通道，否则第二阶段的 handler 会因为
// 通道已关闭而立刻返回，测不到并发峰值。
func TestRelayMaxConnsPerHostBoundsUpstreamConnections(t *testing.T) {
	const requests = 6

	withRelayPoolEnv(t, 90, 2, 300)
	capped := newRelayTransport()
	peakCapped := measureUpstreamPeak(t, capped, requests)
	require.LessOrEqual(t, peakCapped, int64(2),
		"MaxConnsPerHost=2 时同一上游的在途连接不得超过 2")

	withRelayPoolEnv(t, 90, 0, 300)
	uncapped := newRelayTransport()
	peakUncapped := measureUpstreamPeak(t, uncapped, requests)
	require.Greater(t, peakUncapped, int64(2),
		"0 必须仍然是不限制，否则这条开关就成了静默降速")
}

// measureUpstreamPeak 起一个「所有请求都到位后才放行」的上游，返回同一时刻的
// 最大在途连接数（按 handler 侧并发计数）。
func measureUpstreamPeak(t *testing.T, transport *http.Transport, requests int) int64 {
	t.Helper()
	var concurrent, peak int64
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := atomic.AddInt64(&concurrent, 1)
		for {
			old := atomic.LoadInt64(&peak)
			if now <= old || atomic.CompareAndSwapInt64(&peak, old, now) {
				break
			}
		}
		<-release
		atomic.AddInt64(&concurrent, -1)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(server.Close)

	client := &http.Client{Transport: transport}
	t.Cleanup(client.CloseIdleConnections)

	var wg sync.WaitGroup
	wg.Add(requests)
	for i := 0; i < requests; i++ {
		go func(i int) {
			defer wg.Done()
			request, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/?i=%d", server.URL, i), nil)
			if err != nil {
				t.Errorf("构造请求失败: %v", err)
				return
			}
			response, err := client.Do(request)
			if err != nil {
				t.Errorf("请求失败: %v", err)
				return
			}
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
		}(i)
	}
	// 留出时间让不限制的那一组真的把连接开满，再统一放行。
	time.Sleep(500 * time.Millisecond)
	close(release)
	wg.Wait()
	return atomic.LoadInt64(&peak)
}
