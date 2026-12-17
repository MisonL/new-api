package dto

import (
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/require"
)

func TestChannelOtherSettingsGetMaxPromptTokens(t *testing.T) {
	var nilSettings *ChannelOtherSettings
	require.Equal(t, 0, nilSettings.GetMaxPromptTokens())

	require.Equal(t, 0, (&ChannelOtherSettings{}).GetMaxPromptTokens())
	require.Equal(t, 0, (&ChannelOtherSettings{MaxPromptTokens: -5}).GetMaxPromptTokens())
	require.Equal(t, 120000, (&ChannelOtherSettings{MaxPromptTokens: 120000}).GetMaxPromptTokens())
}

func TestChannelOtherSettingsMaxPromptTokensRoundTrip(t *testing.T) {
	settings := ChannelOtherSettings{MaxPromptTokens: 90000}
	encoded, err := kitutil.Marshal(settings)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"max_prompt_tokens":90000`)

	var parsed ChannelOtherSettings
	require.NoError(t, kitutil.Unmarshal(encoded, &parsed))
	require.Equal(t, 90000, parsed.GetMaxPromptTokens())

	emptyEncoded, err := kitutil.Marshal(ChannelOtherSettings{})
	require.NoError(t, err)
	require.NotContains(t, string(emptyEncoded), "max_prompt_tokens", "zero limit must stay absent from the serialized settings")
}
