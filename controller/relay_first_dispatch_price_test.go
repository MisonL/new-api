package controller

import (
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// The pre-loop price snapshot belongs to the group that was current before
// channel selection. When selection resolves a different group, the first
// dispatch must re-price so pre-consumption and the frozen tiered snapshot use
// the serving group's ratio.
func TestFirstDispatchPriceRebindsWhenSelectedGroupChanges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousGroupRatio := ratio_setting.GroupRatio2JSONString()
	previousModelRatio := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatio))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousModelRatio))
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"first-dispatch-probe":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2}`))

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{OriginModelName: "first-dispatch-probe", UserGroup: "default"}
	info.UsingGroup = "vip" // selection resolved the auto group to vip

	stale := types.PriceData{
		GroupRatioInfo:    types.GroupRatioInfo{GroupRatio: 1},
		QuotaToPreConsume: 123,
	}
	rebound, err := firstDispatchPrice(c, info, 100, &types.TokenCountMeta{}, stale, "default")
	require.NoError(t, err)
	require.Equal(t, 2.0, rebound.GroupRatioInfo.GroupRatio)
	require.NotEqual(t, 123, rebound.QuotaToPreConsume)

	unchanged, err := firstDispatchPrice(c, info, 100, &types.TokenCountMeta{}, stale, "vip")
	require.NoError(t, err)
	require.Equal(t, stale.QuotaToPreConsume, unchanged.QuotaToPreConsume)
}
