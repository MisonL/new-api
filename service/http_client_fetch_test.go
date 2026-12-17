package service

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

// setFetchSSRFTestSetting 固定 FetchSetting 并在测试结束还原。fetch 端点路径
// 只用其中的黑白名单与端口白名单；AllowPrivateIp=true 与
// EnableSSRFProtection=false 是故意设置成会"连带放宽"的值——若 fetch 路径
// 误读了全局策略，私网用例会放行、开关关闭用例会 fail-open，两者都应变红。
// httptest 监听随机高位端口，因此 AllowedPorts 置空（不限端口）；端口白名单
// 本身在 common 的 ValidateURLForFetch 单测里单独覆盖。
func setFetchSSRFTestSetting(t *testing.T) {
	t.Helper()
	fetchSetting := system_setting.GetFetchSetting()
	previous := *fetchSetting
	t.Cleanup(func() { *fetchSetting = previous })
	*fetchSetting = system_setting.FetchSetting{
		EnableSSRFProtection:   false,
		AllowPrivateIp:         true,
		DomainFilterMode:       false,
		IpFilterMode:           false,
		AllowedPorts:           []string{},
		ApplyIPFilterForDomain: false,
	}
}

func newFetchTestClient(t *testing.T) *http.Client {
	t.Helper()
	restoreHTTPClientForTest(t)
	InitHttpClient()
	cloned, err := NewFetchEndpointHTTPClient()
	require.NoError(t, err)
	require.Zero(t, cloned.Timeout, "fetch 克隆必须把 Timeout 置 0，时长只由 context 控制")
	return cloned
}

func fetchRequest(t *testing.T, url string, allowPrivate bool, header http.Header) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	require.NoError(t, err)
	if header != nil {
		req.Header = header
	}
	return req.WithContext(common.WithFetchSSRFValidation(req.Context(), allowPrivate))
}

// 全局 EnableSSRFProtection=false 且全局 AllowPrivateIp=true 时，fetch 标记
// 显式 allowPrivate=false 仍必须拒绝私网目标：开关关闭时的入口 fail-closed
// 由 search.Fetch 负责，但 transport 侧的 fetch 路径也不得 fail-open。
func TestFetchTransportRejectsPrivateTargetWhenGlobalProtectionDisabled(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var hit int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hit, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	_, err := client.Do(fetchRequest(t, target.URL, false, nil))
	require.Error(t, err)
	require.Contains(t, err.Error(), "private IP address not allowed")
	require.Zero(t, atomic.LoadInt32(&hit), "上游不得收到请求")
}

// fetch_allow_private=true 是管理员显式 opt-in：不依赖全局开关（此处为
// false），内网地址可达。
func TestFetchTransportAllowsPrivateTargetWhenExplicitlyOptedIn(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	resp, err := client.Do(fetchRequest(t, target.URL, true, nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestFetchTransportRejectsNonHTTPSSchemeEvenWhenPrivateAllowed(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	_, err := client.Do(fetchRequest(t, "file:///etc/passwd", true, nil))
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported protocol")
}

// 跨 origin（不同端口即不同 origin）跳转后 Authorization/Cookie/Referer
// 必须剥离，UA/Accept 保留。
func TestFetchRedirectDropsSensitiveHeadersOnCrossOriginHop(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var seenAuth, seenCookie, seenReferer, seenAccept string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenCookie = r.Header.Get("Cookie")
		seenReferer = r.Header.Get("Referer")
		seenAccept = r.Header.Get("Accept")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/landing", http.StatusFound)
	}))
	defer redirector.Close()

	header := http.Header{}
	header.Set("Authorization", "Bearer secret")
	header.Set("Cookie", "session=abc")
	header.Set("Referer", "https://origin.example/page")
	header.Set("Accept", "text/html")
	resp, err := client.Do(fetchRequest(t, redirector.URL+"/start", true, header))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	require.Empty(t, seenAuth, "跨 origin 跳转后凭据必须剥离")
	require.Empty(t, seenCookie)
	require.Empty(t, seenReferer)
	require.Equal(t, "text/html", seenAccept, "Accept 属于保留头")
}

// 同 origin（同 host 同端口的路径跳转）不剥离：同站规范化跳转应保留凭据。
func TestFetchRedirectKeepsHeadersOnSameOriginHop(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var seenAuth string
	var landed int32
	handler := http.NewServeMux()
	handler.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/landing", http.StatusFound)
	})
	handler.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&landed, 1)
		seenAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	header := http.Header{}
	header.Set("Authorization", "Bearer secret")
	resp, err := client.Do(fetchRequest(t, server.URL+"/start", true, header))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, int32(1), atomic.LoadInt32(&landed))
	require.Equal(t, "Bearer secret", seenAuth, "同 origin 跳转保留凭据")
}

// 允许 5 跳、第 6 跳拒绝：/chain/0 起连续 5 次重定向到 /chain/5 成功；
// /long/0 起第 6 次重定向必须报错，且第 6 跳目标不得收到请求。
func TestFetchRedirectAllowsFiveHopsAndRejectsSixth(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var chainFinal, sixthHit int32
	mux := http.NewServeMux()
	// /chain/0 起 5 次重定向到 /chain/5 结束。
	for i := 0; i < 5; i++ {
		next := "/chain/" + strconv.Itoa(i+1)
		mux.HandleFunc("/chain/"+strconv.Itoa(i), func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, next, http.StatusFound)
		})
	}
	mux.HandleFunc("/chain/5", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&chainFinal, 1)
		w.WriteHeader(http.StatusOK)
	})
	// /long/0 起第 6 次重定向的目标 /long/6 不得收到请求。
	for i := 0; i < 6; i++ {
		next := "/long/" + strconv.Itoa(i+1)
		mux.HandleFunc("/long/"+strconv.Itoa(i), func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, next, http.StatusFound)
		})
	}
	mux.HandleFunc("/long/6", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&sixthHit, 1)
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	resp, err := client.Do(fetchRequest(t, server.URL+"/chain/0", true, nil))
	require.NoError(t, err, "5 跳重定向必须允许")
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, int32(1), atomic.LoadInt32(&chainFinal))

	_, err = client.Do(fetchRequest(t, server.URL+"/long/0", true, nil))
	require.Error(t, err, "第 6 跳必须拒绝")
	require.Contains(t, err.Error(), "stopped after 5 fetch redirects")
	require.Zero(t, atomic.LoadInt32(&sixthHit), "第 6 跳目标不得收到请求")
}

// sticky 剥离用例（能抓到"只比当前跳"的缺陷实现）：origin -> mid 跨域，
// 之后 mid -> mid/mid2 是跨域后的同域跳（同一 server、同端口）。若剥离只看
// 上一跳与当前跳，mid2 这一跳会被误判为同域而重新带上 Cookie；正确实现从
// via 链推导"已经跨界过"，mid2 与最终回到 origin 的 landing 都必须剥离。
func TestFetchRedirectStickyStripAcrossSubsequentHops(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var seenCookieMid2, seenCookieLanding string
	var landedMid2, landedLanding int32
	var midURL string
	handler := http.NewServeMux()
	handler.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, midURL, http.StatusFound)
	})
	handler.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&landedLanding, 1)
		seenCookieLanding = r.Header.Get("Cookie")
		w.WriteHeader(http.StatusOK)
	})
	origin := httptest.NewServer(handler)
	defer origin.Close()
	originURL := origin.URL

	midHandler := http.NewServeMux()
	midHandler.HandleFunc("/mid", func(w http.ResponseWriter, r *http.Request) {
		// 同一 server 的相对跳转：跨域之后的同域跳。
		http.Redirect(w, r, "/mid2", http.StatusFound)
	})
	midHandler.HandleFunc("/mid2", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&landedMid2, 1)
		seenCookieMid2 = r.Header.Get("Cookie")
		http.Redirect(w, r, originURL+"/landing", http.StatusFound)
	})
	mid := httptest.NewServer(midHandler)
	defer mid.Close()
	midURL = mid.URL + "/mid"

	header := http.Header{}
	header.Set("Cookie", "session=abc")
	resp, err := client.Do(fetchRequest(t, originURL+"/start", true, header))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, int32(1), atomic.LoadInt32(&landedMid2), "mid2 必须收到请求")
	require.Equal(t, int32(1), atomic.LoadInt32(&landedLanding), "landing 必须收到请求")

	require.Empty(t, seenCookieMid2, "跨域后的后续跳（即使同域）也必须剥离 Cookie")
	require.Empty(t, seenCookieLanding, "回到原 host 的跳也不得恢复 Cookie")
}

// 跨域后回到原 host：Cookie 不得恢复（sticky 剥离）。
func TestFetchRedirectDoesNotRestoreHeadersAfterReturningToOrigin(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var seenCookie string
	var landed int32
	var midURL string
	handler := http.NewServeMux()
	handler.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, midURL, http.StatusFound)
	})
	handler.HandleFunc("/landing", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&landed, 1)
		seenCookie = r.Header.Get("Cookie")
		w.WriteHeader(http.StatusOK)
	})
	origin := httptest.NewServer(handler)
	defer origin.Close()
	originURL := origin.URL

	mid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, originURL+"/landing", http.StatusFound)
	}))
	defer mid.Close()
	midURL = mid.URL + "/mid"

	header := http.Header{}
	header.Set("Cookie", "session=abc")
	resp, err := client.Do(fetchRequest(t, originURL+"/start", true, header))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, int32(1), atomic.LoadInt32(&landed), "最终必须回到原 host 并取到响应")

	require.Empty(t, seenCookie, "跨域后回到原 host 也不得恢复 Cookie")
}

// 逐跳复检：首跳合法、重定向目标端口不在白名单时必须拒绝（端口白名单是
// 所有跳都适用的策略）。
func TestFetchRedirectRevalidatesPortWhitelistPerHop(t *testing.T) {
	setFetchSSRFTestSetting(t)
	client := newFetchTestClient(t)

	var hit int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hit, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/landing", http.StatusFound)
	}))
	defer redirector.Close()

	// 只放行 redirector 的端口；target 端口不在白名单。
	redirectorURL, parseErr := url.Parse(redirector.URL)
	require.NoError(t, parseErr)
	fetchSetting := system_setting.GetFetchSetting()
	fetchSetting.AllowedPorts = []string{redirectorURL.Port()}

	_, err := client.Do(fetchRequest(t, redirector.URL+"/start", true, nil))
	require.Error(t, err, "重定向到白名单外端口必须被拒")
	require.Contains(t, err.Error(), "blocked")
	require.Zero(t, atomic.LoadInt32(&hit), "白名单外目标不得收到请求")
}
