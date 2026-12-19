// unmatched_tool_policy 分流测试：工具与 tool_choice 命中而消息不匹配时，
// 原生渠道（Anthropic/AWS/Vertex）原样透传；其余渠道默认 reject 400 并带
// 指向边车形态的文案；strip 剥离 tools/tool_choice 后继续透传。
package relay

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/stretchr/testify/require"
)

func TestClaudeSearchSidecarPartialMatchPolicy(t *testing.T) {
	server := sidecarFixtureServer(t, sidecarSearxngResults)

	t.Run("非原生渠道默认 reject 400", func(t *testing.T) {
		c, recorder := setupClaudeSidecarTest(t, server.URL)
		seedSidecarUserAndToken(t, 100000)
		req := sidecarClaudeRequest(true, "q")
		req.Messages[0].Content = "reworded prompt"
		info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
		handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
		require.True(t, handled)
		require.NotNil(t, apiErr)
		require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		require.Contains(t, apiErr.Error(), "边车形态")
		require.Zero(t, recorder.Body.Len())
		require.Nil(t, info.Billing, "reject 不建计费会话")
	})

	t.Run("strip 剥离工具并透传", func(t *testing.T) {
		c, recorder := setupClaudeSidecarTest(t, server.URL)
		seedSidecarUserAndToken(t, 100000)
		require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, map[string]string{
			"unmatched_tool_policy": "strip",
		}))
		req := sidecarClaudeRequest(true, "q")
		req.Messages[0].Content = "reworded prompt"
		info := sidecarRelayInfo(req, true, constant.APITypeOpenAI)
		handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
		require.False(t, handled)
		require.Nil(t, apiErr)
		require.Nil(t, req.Tools, "strip 必须剥离 tools")
		require.Nil(t, req.ToolChoice, "strip 必须剥离 tool_choice")
		require.Zero(t, recorder.Body.Len())
	})

	t.Run("原生渠道透传不改写", func(t *testing.T) {
		c, recorder := setupClaudeSidecarTest(t, server.URL)
		seedSidecarUserAndToken(t, 100000)
		for _, apiType := range []int{constant.APITypeAnthropic, constant.APITypeAws, constant.APITypeVertexAi} {
			req := sidecarClaudeRequest(true, "q")
			req.Messages[0].Content = "reworded prompt"
			info := sidecarRelayInfo(req, true, apiType)
			handled, apiErr := TryHandleClaudeSearchSidecar(c, info)
			require.False(t, handled, "原生渠道（%d）必须走原透传路径", apiType)
			require.Nil(t, apiErr)
			require.NotNil(t, req.Tools, "原生渠道不得剥离 tools")
			require.NotNil(t, req.ToolChoice)
		}
		require.Zero(t, recorder.Body.Len())
	})
}
