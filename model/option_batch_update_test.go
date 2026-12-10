package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

// Related routing options must be persisted together: a rejected value in one
// of them must not leave the others half-applied.
func TestUpdateOptionsRejectsBatchWithoutPartialWrite(t *testing.T) {
	previousOptionMap := common.OptionMap
	previousQuotaPerUnit := common.QuotaPerUnit
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
		common.QuotaPerUnit = previousQuotaPerUnit
	})

	err := UpdateOptions(map[string]string{
		"channel_routing_setting.default_mode": "traditional",
		"QuotaPerUnit":                         "NaN",
	})
	require.Error(t, err, "the invalid value must reject the whole batch")

	var persisted Option
	require.Error(t, DB.First(&persisted, "key = ?", "channel_routing_setting.default_mode").Error,
		"no option may be written when the batch is rejected")
	_, published := common.OptionMap["channel_routing_setting.default_mode"]
	require.False(t, published)
}

func TestUpdateOptionsPublishesAllKeys(t *testing.T) {
	previousOptionMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
	})

	require.NoError(t, UpdateOptions(map[string]string{
		"channel_routing_setting.default_mode": "traditional",
		"channel_routing_setting.group_modes":  "{}",
	}))

	var persisted Option
	require.NoError(t, DB.First(&persisted, "key = ?", "channel_routing_setting.default_mode").Error)
	require.Equal(t, "traditional", persisted.Value)
	require.Equal(t, "traditional", common.OptionMap["channel_routing_setting.default_mode"])
	_, published := common.OptionMap["channel_routing_setting.group_modes"]
	require.True(t, published)
}
