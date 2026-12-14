package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/require"
)

// routingSettingSnapshot captures the ConfigManager state a test is about to
// touch: UpdateOptions publishes through updateOptionMap into the registered
// config modules, and that snapshot outlives common.OptionMap, so tests that
// write routing options must restore it or later runs observe their values.
func routingSettingSnapshot(t *testing.T) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	for key, value := range config.GlobalConfig.ExportAllConfigs() {
		if strings.HasPrefix(key, "channel_routing_setting.") {
			snapshot[strings.TrimPrefix(key, "channel_routing_setting.")] = value
		}
	}
	return snapshot
}

func restoreRoutingSettingSnapshot(t *testing.T, snapshot map[string]string) {
	t.Helper()
	if len(snapshot) == 0 {
		return
	}
	require.NoError(t, config.GlobalConfig.Update("channel_routing_setting", snapshot),
		"restore the channel_routing_setting snapshot the test overwrote")
}

// Related routing options must be persisted together: a rejected value in one
// of them must not leave the others half-applied.
func TestUpdateOptionsRejectsBatchWithoutPartialWrite(t *testing.T) {
	routingBefore := routingSettingSnapshot(t)
	previousOptionMap := common.OptionMap
	previousQuotaPerUnit := common.QuotaPerUnit
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
		common.QuotaPerUnit = previousQuotaPerUnit
		restoreRoutingSettingSnapshot(t, routingBefore)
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

// A batch publish must keep the seeded defaults. common.OptionMap starts from
// InitOptionMap's defaults plus module exports; an options-table-shaped
// rebuild would drop every key without a persisted row, and the settings
// endpoint (/api/option) lists OptionMap, so admins would lose fields
// mid-session after saving routing options.
func TestUpdateOptionsKeepsSeededOptionMapEntries(t *testing.T) {
	routingBefore := routingSettingSnapshot(t)
	previousOptionMap := common.OptionMap
	common.OptionMap = map[string]string{
		"PasswordLoginEnabled":    "true",
		"ChannelDisableThreshold": "5",
	}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
		restoreRoutingSettingSnapshot(t, routingBefore)
	})

	require.NoError(t, UpdateOptions(map[string]string{
		"channel_routing_setting.default_mode": "traditional",
	}))

	require.Equal(t, "true", common.OptionMap["PasswordLoginEnabled"],
		"a seeded default without a persisted row must survive a batch publish")
	require.Equal(t, "5", common.OptionMap["ChannelDisableThreshold"])
	require.Equal(t, "traditional", common.OptionMap["channel_routing_setting.default_mode"])
}

func TestUpdateOptionsPublishesAllKeys(t *testing.T) {
	routingBefore := routingSettingSnapshot(t)
	previousOptionMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		DB.Exec("DELETE FROM options")
		common.OptionMap = previousOptionMap
		restoreRoutingSettingSnapshot(t, routingBefore)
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
	// The write also lands in the ConfigManager snapshot, which is why the
	// cleanup must restore it; this assertion keeps the restore load-bearing.
	exported := config.GlobalConfig.ExportAllConfigs()
	require.Equal(t, "traditional", exported["channel_routing_setting.default_mode"])
	require.Equal(t, "{}", exported["channel_routing_setting.group_modes"],
		"both keys of the batch must be published to the module snapshot")
}
