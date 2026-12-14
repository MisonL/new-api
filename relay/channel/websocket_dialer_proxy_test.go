package channel

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

// 渠道设置代理时 WSS 上游必须与 HTTP 中继走同一个出口；只对 HTTP 生效会让
// realtime 等 WSS 路径绕过代理直连，需要代理才能出网的渠道直接连接失败。
func TestBuildUpstreamWebsocketDialerHonorsChannelProxy(t *testing.T) {
	info := &common.RelayInfo{ChannelMeta: &common.ChannelMeta{}}
	info.ChannelSetting.Proxy = "http://user:pass@127.0.0.1:7890"

	dialer, err := buildUpstreamWebsocketDialer(info)
	require.NoError(t, err)
	require.NotNil(t, dialer.Proxy, "http 代理必须交给 websocket 拨号器")

	req, err := http.NewRequest(http.MethodGet, "wss://upstream.example.com/realtime", nil)
	require.NoError(t, err)
	proxyURL, err := dialer.Proxy(req)
	require.NoError(t, err)
	require.NotNil(t, proxyURL)
	require.Equal(t, "127.0.0.1:7890", proxyURL.Host)
	require.Equal(t, "user", proxyURL.User.Username())
}

func TestBuildUpstreamWebsocketDialerSupportsSocks(t *testing.T) {
	info := &common.RelayInfo{ChannelMeta: &common.ChannelMeta{}}
	info.ChannelSetting.Proxy = "socks5://127.0.0.1:1080"

	dialer, err := buildUpstreamWebsocketDialer(info)
	require.NoError(t, err)
	require.Nil(t, dialer.Proxy, "socks 代理不应再叠加环境代理")
	require.NotNil(t, dialer.NetDialContext, "socks 代理必须接管拨号")
}

func TestBuildUpstreamWebsocketDialerWithoutProxyKeepsDefault(t *testing.T) {
	dialer, err := buildUpstreamWebsocketDialer(&common.RelayInfo{ChannelMeta: &common.ChannelMeta{}})
	require.NoError(t, err)
	require.NotNil(t, dialer.Proxy, "未配置渠道代理时保持默认的环境代理行为")
	require.Nil(t, dialer.NetDialContext)
}

func TestBuildUpstreamWebsocketDialerRejectsUnknownScheme(t *testing.T) {
	info := &common.RelayInfo{ChannelMeta: &common.ChannelMeta{}}
	info.ChannelSetting.Proxy = "ftp://127.0.0.1:21"
	_, err := buildUpstreamWebsocketDialer(info)
	require.Error(t, err, "不支持的代理协议必须显式失败，而不是静默直连")
}
