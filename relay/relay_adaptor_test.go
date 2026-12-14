package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	"github.com/stretchr/testify/require"
)

func TestGetAdaptorAgnesDefaultsToAgnesCatalog(t *testing.T) {
	t.Parallel()

	adaptor := GetAdaptor(constant.APITypeAgnes)

	require.NotNil(t, adaptor)
	require.Equal(t, openai.AgnesModelList, adaptor.GetModelList())
	require.Equal(t, openai.AgnesChannelName, adaptor.GetChannelName())
}

// TestGetAdaptorRejectsChannelTypesWithoutRelayProtocol pins the fail-closed
// chain: an unmapped channel type yields no usable API type, so GetAdaptor
// returns nil and handlers answer with an explicit invalid_api_type error
// instead of relaying through the OpenAI protocol.
func TestGetAdaptorRejectsChannelTypesWithoutRelayProtocol(t *testing.T) {
	t.Parallel()

	for _, channelType := range []int{99, constant.ChannelTypeUnknown, constant.ChannelTypeSora, constant.ChannelTypeMidjourney} {
		apiType, ok := common.ChannelType2APIType(channelType)
		require.False(t, ok, "channel type %d must not map to a relay protocol", channelType)
		require.Equal(t, -1, apiType)
		require.Nil(t, GetAdaptor(apiType), "channel type %d must not obtain an adaptor", channelType)
	}
}

// TestEveryMappedAPITypeHasAdaptor：凡声明了中继协议的渠道类型，其 APIType
// 必须有 adaptor。映射存在而 adaptor case 被删除（如 AIProxyLibrary）会让该
// 渠道类型变成死类型，所有中继请求都以 invalid api type 失败。
func TestEveryMappedAPITypeHasAdaptor(t *testing.T) {
	for channelType := range constant.ChannelTypeNames {
		apiType, ok := common.ChannelType2APIType(channelType)
		if !ok {
			continue
		}
		require.NotNil(t, GetAdaptor(apiType),
			"channel type %d (%s) maps to api type %d without an adaptor",
			channelType, constant.GetChannelTypeName(channelType), apiType)
	}
}
