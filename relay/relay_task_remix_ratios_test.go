package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// remixNilEstimator 复刻 sora 适配器对 remix 的行为：倍率已在
// ResolveOriginTask 中从原任务提取，EstimateBilling 返回 nil。
type remixNilEstimator struct{}

func (remixNilEstimator) EstimateBilling(_ *gin.Context, _ *relaycommon.RelayInfo) map[string]float64 {
	return nil
}

// remix 提交的时长/分辨率倍率由 ResolveOriginTask 从原任务提取，写入
// info.PriceData.OtherRatios。ModelPriceHelperPerCall 会重建整个 PriceData，
// 这些倍率必须在重建后灌回，否则预扣费按无倍率的基础价计算、整段时长与
// 分辨率倍率被少扣（sora remix 的 EstimateBilling 返回 nil，没有第二个来源）。
func TestPriceTaskSubmissionKeepsRemixCarriedRatios(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	newInfo := func() *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			UsingGroup:  "default",
			UserGroup:   "default",
			UserSetting: dto.UserSetting{AcceptUnsetRatioModel: true},
		}
	}

	// sora-2-pro 的默认固定价格为 0.3，基础额度与 ModelPriceHelperPerCall 的
	// 计算方式保持一致。
	baseQuota := int(0.3 * common.QuotaPerUnit * 1.0)
	require.Greater(t, baseQuota, 0)

	plain := newInfo()
	require.Nil(t, priceTaskSubmission(c, plain, "sora-2-pro", remixNilEstimator{}))
	require.Equal(t, baseQuota, plain.PriceData.Quota, "无倍率时按基础价预扣")

	remix := newInfo()
	remix.PriceData.AddOtherRatio("seconds", 10)
	remix.PriceData.AddOtherRatio("size", 5.0/3.0)
	require.Nil(t, priceTaskSubmission(c, remix, "sora-2-pro", remixNilEstimator{}))

	secondsQuota := common.SafeQuotaIntFromFloat64(float64(baseQuota) * 10)
	wantQuota := common.SafeQuotaIntFromFloat64(float64(secondsQuota) * (5.0 / 3.0))
	require.Equal(t, wantQuota, remix.PriceData.Quota,
		"remix 携带的时长/分辨率倍率必须应用到预扣额度")
	require.Greater(t, remix.PriceData.Quota, baseQuota, "带倍率的 remix 不得按基础价预扣")
}
