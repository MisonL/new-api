package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// 顶点渠道的部署地区会直接喂给 GetModelRegion按字段做字符串断言。
// {"default":123}能通过「default非空」的旧校验，却在请求时 panic，必须
// 在渠道校验层拒绝。
func TestValidateChannelRejectsNonStringVertexRegion(t *testing.T) {
	channel := &model.Channel{
		Type:   constant.ChannelTypeVertexAi,
		Key:    "test-key",
		Name:   "vertex-region-type",
		Models: "gemini-2.5-pro",
		Group:  "default",
		Other:  `{"default":123}`,
	}
	_, err := validateChannel(channel, false)
	require.Error(t, err)
	require.Contains(t, err.Error(), "必须是字符串")
}

func TestValidateChannelAcceptsStringVertexRegions(t *testing.T) {
	channel := &model.Channel{
		Type:   constant.ChannelTypeVertexAi,
		Key:    "test-key",
		Name:   "vertex-region-string",
		Models: "gemini-2.5-pro",
		Group:  "default",
		Other:  `{"default":"us-central1","gemini-2.5-pro":"europe-west1"}`,
	}
	_, err := validateChannel(channel, false)
	require.NoError(t, err)
}
