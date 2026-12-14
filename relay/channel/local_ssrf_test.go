package channel

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// TestMain keeps channel package fake upstreams behind the real SSRF
// transport while allowing httptest.Server's randomly assigned loopback ports.
func TestMain(m *testing.M) {
	setting := system_setting.GetFetchSetting()
	previous := *setting
	*setting = system_setting.FetchSetting{
		EnableSSRFProtection:   true,
		AllowPrivateIp:         true,
		DomainFilterMode:       false,
		IpFilterMode:           false,
		AllowedPorts:           []string{"1-65535"},
		ApplyIPFilterForDomain: true,
	}
	// doRequest 走 service.GetHttpClient()。此前只有部分用例自己调用
	// InitHttpClient，其余用例借它们的副作用才拿到非空 client：单独
	// `-run` 或在 -shuffle 下排在前面时 client 为 nil，doRequestWithClient
	// 直接空指针 panic。在这里初始化一次，保证每个用例都有独立于顺序的起点。
	service.InitHttpClient()
	code := m.Run()
	*setting = previous
	os.Exit(code)
}
