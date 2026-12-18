package search

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/service"
)

// TestMain 初始化共享 HTTP 客户端：搜索适配器一律走 service.GetHttpClient()
// 的克隆客户端，未初始化时 NewSearchBackendHTTPClient 会显式报错。
func TestMain(m *testing.M) {
	service.InitHttpClient()
	os.Exit(m.Run())
}
