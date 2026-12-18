package claudemessages

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 这些用例钉住 P-4.20–P-4.22 恢复的本地严格性（9.2 #2/#4/#6 同族）：
// 缺 source / 未知 source.type / 非法 base64 字段 / tool_use 缺 id/name /
// tool_result 角色与必填 / 名字解析失败——上游形态在这些输入上静默降级、
// 产出错误 payload，甚至 nil 解引用。

func convertOneMessage(t *testing.T, role string, content any) (*dto.GeneralOpenAIRequest, error) {
	t.Helper()
	return ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
		Model:     "claude-test",
		MaxTokens: lo.ToPtr(uint(64)),
		Messages:  []dto.ClaudeMessage{{Role: role, Content: content}},
	}, &convmeta.Values{})
}

func TestClaudeMessagesRequestToOpenAIChatRejectsMalformedImageBlocks(t *testing.T) {
	cases := []struct {
		name   string
		source *dto.ClaudeMessageSource
		want   string
	}{
		{"missing source", nil, "is missing source"},
		{"unknown source type", &dto.ClaudeMessageSource{Type: "file", Data: "abc"}, "is not supported"},
		{"base64 non-string data", &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: 42}, "data must be a string"},
		{"base64 missing media_type", &dto.ClaudeMessageSource{Type: "base64", Data: "abcd"}, "requires media_type and data"},
		{"base64 empty data", &dto.ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: "  "}, "requires media_type and data"},
		{"base64 non-image media_type", &dto.ClaudeMessageSource{Type: "base64", MediaType: "text/plain", Data: "abcd"}, "unsupported media_type"},
		{"url missing url", &dto.ClaudeMessageSource{Type: "url", MediaType: "image/png"}, "requires url"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := convertOneMessage(t, "user", []dto.ClaudeMediaMessage{
				{Type: "image", Source: c.source},
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
		})
	}
}

func TestClaudeMessagesRequestToOpenAIChatForwardsURLImageSource(t *testing.T) {
	got, err := convertOneMessage(t, "user", []dto.ClaudeMediaMessage{{
		Type:   "image",
		Source: &dto.ClaudeMessageSource{Type: "url", MediaType: "image/jpeg", Url: "https://example.com/a.jpg"},
	}})
	require.NoError(t, err)

	parts := got.Messages[0].ParseContent()
	require.Len(t, parts, 1)
	require.Equal(t, dto.ContentTypeImageURL, parts[0].Type)
	image := parts[0].GetImageMedia()
	require.NotNil(t, image)
	assert.Equal(t, "https://example.com/a.jpg", image.Url)
	assert.Equal(t, "image/jpeg", image.MimeType)
}

func TestClaudeMessagesRequestToOpenAIChatRejectsToolUseWithoutIDOrName(t *testing.T) {
	cases := []struct {
		name string
		call dto.ClaudeMediaMessage
	}{
		{"missing id", dto.ClaudeMediaMessage{Type: "tool_use", Name: "read_file", Input: map[string]any{}}},
		{"missing name", dto.ClaudeMediaMessage{Type: "tool_use", Id: "toolu_1", Input: map[string]any{}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := convertOneMessage(t, "assistant", []dto.ClaudeMediaMessage{c.call})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "requires id and name")
		})
	}
}

func TestClaudeMessagesRequestToOpenAIChatRejectsMalformedToolResults(t *testing.T) {
	t.Run("tool_result in assistant message", func(t *testing.T) {
		_, err := convertOneMessage(t, "assistant", []dto.ClaudeMediaMessage{{
			Type: "tool_result", ToolUseId: "toolu_1", Content: "done",
		}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "must be in a user message")
	})

	t.Run("missing tool_use_id", func(t *testing.T) {
		_, err := convertOneMessage(t, "user", []dto.ClaudeMediaMessage{{
			Type: "tool_result", Content: "done",
		}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "requires tool_use_id")
	})

	t.Run("unresolvable tool name", func(t *testing.T) {
		_, err := convertOneMessage(t, "user", []dto.ClaudeMediaMessage{{
			Type: "tool_result", ToolUseId: "toolu_missing", Content: "done",
		}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot resolve tool name")
	})

	t.Run("name resolved from earlier tool_use", func(t *testing.T) {
		got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
			Model:     "claude-test",
			MaxTokens: lo.ToPtr(uint(64)),
			Messages: []dto.ClaudeMessage{
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{{
					Type: "tool_use", Id: "toolu_1", Name: "read_file", Input: map[string]any{},
				}}},
				{Role: "user", Content: []dto.ClaudeMediaMessage{{
					Type: "tool_result", ToolUseId: "toolu_1", Content: "done",
				}}},
			},
		}, &convmeta.Values{})
		require.NoError(t, err)
		var toolMessage *dto.Message
		for index := range got.Messages {
			if got.Messages[index].Role == "tool" {
				toolMessage = &got.Messages[index]
			}
		}
		require.NotNil(t, toolMessage)
		require.NotNil(t, toolMessage.Name)
		assert.Equal(t, "read_file", *toolMessage.Name)
	})
}
