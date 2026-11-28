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
