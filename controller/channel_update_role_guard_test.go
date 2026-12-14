package controller

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// GetChannelKey 是 Root+ secure verification独占的接口，列表也刻意 Omit key。
// 但普通管理员可以 PUT base_url，再调用同属 AdminAuth的 fetch_models/:id
// 或 test/:id，让网关带着保留的原密钥向新地址发请求，等于绕过 Root门读取
// 上游凭据。上游地址、密钥与代理必须只允许 Root修改。
func TestUpdateChannelRequiresRootForUpstreamCredentialFields(t *testing.T) {
	db := setupChannelControllerTestDB(t)

	channel := &model.Channel{
		Id:     4450,
		Name:   "root-guard",
		Key:    "sk-upstream-secret",
		Type:   1,
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "gpt-4o",
	}
	baseURL := "https://legit.example"
	channel.BaseURL = &baseURL
	require.NoError(t, db.Create(channel).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":       channel.Id,
		"type":     channel.Type,
		"key":      channel.Key,
		"status":   channel.Status,
		"name":     channel.Name,
		"group":    channel.Group,
		"models":   channel.Models,
		"base_url": "https://attacker.example",
	})
	ctx.Set("role", common.RoleAdminUser)
	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.False(t, response.Success, "非 Root管理员不得修改渠道上游地址")

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, "https://legit.example", loaded.GetBaseURL(),
		"被拒绝的请求不得改动上游地址")
	require.Equal(t, "sk-upstream-secret", loaded.Key,
		"保留的原密钥不得被导向攻击者地址")
}

func TestUpdateChannelRootCanChangeUpstreamAddress(t *testing.T) {
	db := setupChannelControllerTestDB(t)

	channel := &model.Channel{
		Id:     4451,
		Name:   "root-allowed",
		Key:    "sk-root-allowed",
		Type:   1,
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "gpt-4o",
	}
	baseURL := "https://legit.example"
	channel.BaseURL = &baseURL
	require.NoError(t, db.Create(channel).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPut, fmt.Sprintf("/api/channel/%d", channel.Id), map[string]any{
		"id":       channel.Id,
		"type":     channel.Type,
		"key":      channel.Key,
		"status":   channel.Status,
		"name":     channel.Name,
		"group":    channel.Group,
		"models":   channel.Models,
		"base_url": "https://new-upstream.example",
	})
	UpdateChannel(ctx)

	response := decodeChannelAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)

	loaded, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Equal(t, "https://new-upstream.example", loaded.GetBaseURL())
}
