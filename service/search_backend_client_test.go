package service

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func restoreHTTPClientForTest(t *testing.T) {
	t.Helper()
	previous := httpClient
	t.Cleanup(func() { httpClient = previous })
}

func TestNewSearchBackendHTTPClientRequiresInit(t *testing.T) {
	restoreHTTPClientForTest(t)
	httpClient = nil
	_, err := NewSearchBackendHTTPClient()
	require.Error(t, err)
}

func TestNewSearchBackendHTTPClientClearsTimeoutAndRejectsRedirect(t *testing.T) {
	restoreHTTPClientForTest(t)

	previousTimeout := common.RelayTimeout
	common.RelayTimeout = 5
	t.Cleanup(func() { common.RelayTimeout = previousTimeout })
	InitHttpClient()
	require.Equal(t, 5*time.Second, GetHttpClient().Timeout, "共享 client 带整体超时是克隆必须清零的前提")

	cloned, err := NewSearchBackendHTTPClient()
	require.NoError(t, err)
	require.Zero(t, cloned.Timeout, "克隆后必须把 Timeout 置 0，时长只由 context 控制")
	require.NotSame(t, GetHttpClient(), cloned)

	var followed int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&followed, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/landing", http.StatusFound)
	}))
	defer redirector.Close()

	req, err := http.NewRequest(http.MethodGet, redirector.URL+"/start", nil)
	require.NoError(t, err)
	resp, err := cloned.Do(req)
	require.NoError(t, err, "ErrUseLastResponse 让 3xx 以响应返回而不是错误")
	defer resp.Body.Close()
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Zero(t, atomic.LoadInt32(&followed), "不得跟随重定向到未配置目标")

	// 直接断言 CheckRedirect 的返回值语义：ErrUseLastResponse。
	err = cloned.CheckRedirect(req, nil)
	require.ErrorIs(t, err, http.ErrUseLastResponse)
}
