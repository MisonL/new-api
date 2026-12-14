package openai

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/service"
)

// 本包的部分流式用例会走到输出 token 估算（tiktoken 编码器）。生产由
// main 在启动时初始化，测试进程需要同样初始化，否则估算路径解引用空编码器。
func TestMain(m *testing.M) {
	service.InitTokenEncoders()
	os.Exit(m.Run())
}
