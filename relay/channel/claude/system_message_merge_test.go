package claude

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 相邻的同角色消息会被合并成一条。旧实现用 strings.Trim(..., "\"") 去掉合并
// 结果首尾的引号，内容是引用语时正文引号被吞掉，指令语义被改写。
func TestClaudeMessageMergeKeepsQuotes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	request, err := convertOpenAIRequestToClaude(c, dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{Role: "user", Content: `"quoted instruction"`},
			{Role: "user", Content: "second instruction"},
		},
	})
	require.NoError(t, err)
	require.Len(t, request.Messages, 1)
	require.Equal(t, `"quoted instruction" second instruction`, request.Messages[0].Content)
}

func TestClaudeMessageMergeKeepsSingleQuotedContent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	request, err := convertOpenAIRequestToClaude(c, dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{Role: "user", Content: `"only"`},
			{Role: "user", Content: "next"},
		},
	})
	require.NoError(t, err)
	require.Len(t, request.Messages, 1)
	require.Equal(t, `"only" next`, request.Messages[0].Content)
}
