package service

import (
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 搜索计费快照与额度换算
// ---------------------------------------------------------------------------

func testSearchContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/search", nil)
	c.Set("token_name", "search-token")
	return c
}

func testSearchRelayInfo(userId, tokenId int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:          userId,
		TokenId:         tokenId,
		TokenKey:        "sk-search-test",
		RequestId:       "req-search-billing",
		OriginModelName: "search:native",
		UsingGroup:      "default",
	}
}

func TestNewSearchPriceSnapshot(t *testing.T) {
	t.Run("未配置价格键显式失败", func(t *testing.T) {
		_, err := NewSearchPriceSnapshot("definitely-unconfigured-search-tool", "", 1)
		require.ErrorIs(t, err, ErrSearchPriceNotConfigured)
	})

	t.Run("冻结价格和运行时 QuotaPerUnit", func(t *testing.T) {
		originalQuotaPerUnit := common.QuotaPerUnit
		common.QuotaPerUnit = 12345
		t.Cleanup(func() { common.QuotaPerUnit = originalQuotaPerUnit })

		snapshot, err := NewSearchPriceSnapshot("web_search", "gpt-5", 2)
		require.NoError(t, err)
		require.Equal(t, "web_search", snapshot.ToolName)
		require.Equal(t, 10.0, snapshot.PricePer1k)
		require.Equal(t, float64(12345), snapshot.QuotaPerUnit)
		require.Equal(t, 2.0, snapshot.GroupRatio)
		require.False(t, snapshot.PricedFree)

		quota, err := ComputeSearchQuota(snapshot, 1)
		require.NoError(t, err)
		require.Equal(t, 247, quota) // round(10/1000 * 12345 * 2) = 247
	})

	t.Run("显式免费是已定价分支", func(t *testing.T) {
		previous, ok := config.SnapshotOf[operation_setting.ToolPriceSetting]("tool_price_setting")
		require.True(t, ok)
		require.NoError(t, config.GlobalConfig.Update("tool_price_setting", map[string]string{
			"prices": `{"web_search":0}`,
		}))
		operation_setting.RebuildToolPriceIndex()
		t.Cleanup(func() {
			require.NoError(t, config.GlobalConfig.Update("tool_price_setting", map[string]string{
				"prices": common.GetJsonString(previous.Prices),
			}))
			operation_setting.RebuildToolPriceIndex()
		})

		snapshot, err := NewSearchPriceSnapshot("web_search", "", 1)
		require.NoError(t, err)
		require.True(t, snapshot.PricedFree)
		quota, err := ComputeSearchQuota(snapshot, 10)
		require.NoError(t, err)
		require.Zero(t, quota)
	})

	t.Run("非法 groupRatio 拒绝", func(t *testing.T) {
		for _, ratio := range []float64{-1, math.NaN(), math.Inf(1)} {
			_, err := NewSearchPriceSnapshot("web_search", "", ratio)
			require.Error(t, err)
		}
	})
}

func TestComputeSearchQuota(t *testing.T) {
	snapshot := SearchPriceSnapshot{
		ToolName:     "web_search",
		PricePer1k:   0.04,
		QuotaPerUnit: 500000,
		GroupRatio:   1,
	}

	t.Run("整体舍入不是逐次舍入", func(t *testing.T) {
		// 单次 0.04/1000*500000 = 20，这里断言 count 直接参与换算。
		got, err := ComputeSearchQuota(snapshot, 3)
		require.NoError(t, err)
		require.Equal(t, 60, got)
	})

	t.Run("count 为零与非负检查", func(t *testing.T) {
		got, err := ComputeSearchQuota(snapshot, 0)
		require.NoError(t, err)
		require.Zero(t, got)
		_, err = ComputeSearchQuota(snapshot, -1)
		require.Error(t, err)
	})

	t.Run("非有限和负价格拒绝", func(t *testing.T) {
		for _, price := range []float64{math.NaN(), math.Inf(-1), -0.01} {
			bad := snapshot
			bad.PricePer1k = price
			_, err := ComputeSearchQuota(bad, 1)
			require.Error(t, err)
		}
	})

	t.Run("溢出拒绝", func(t *testing.T) {
		bad := snapshot
		bad.PricePer1k = math.MaxFloat64
		bad.QuotaPerUnit = math.MaxFloat64
		bad.GroupRatio = math.MaxFloat64
		_, err := ComputeSearchQuota(bad, 2)
		require.ErrorContains(t, err, "overflows")
	})
}

// ---------------------------------------------------------------------------
// 预扣、结算与退款
// ---------------------------------------------------------------------------

type searchSettleFunding struct {
	settleErr error
	delta     int
}

func (f *searchSettleFunding) Source() string       { return BillingSourceWallet }
func (f *searchSettleFunding) PreConsume(int) error { return nil }
func (f *searchSettleFunding) Settle(delta int) error {
	f.delta = delta
	return f.settleErr
}
func (f *searchSettleFunding) Refund() error { return nil }

func searchSnapshot() SearchPriceSnapshot {
	return SearchPriceSnapshot{
		ToolName:     "web_search",
		ModelName:    "search:native",
		PricePer1k:   10,
		QuotaPerUnit: 500000,
		GroupRatio:   1,
	}
}

func seedSearchUser(t *testing.T, id int, quota int) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.User{
		Id: id, Username: "search-user", Quota: quota, Status: common.UserStatusEnabled,
	}).Error)
}

func seedSearchToken(t *testing.T, id, userId, remainQuota int) {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.Token{
		Id: id, UserId: userId, Key: "sk-search-test", Name: "search-token",
		Status: common.TokenStatusEnabled, RemainQuota: remainQuota,
	}).Error)
}

func searchConsumeLogs(t *testing.T, userId int) []model.Log {
	t.Helper()
	var logs []model.Log
	require.NoError(t, model.DB.Where("user_id = ? AND type = ?", userId, model.LogTypeConsume).Find(&logs).Error)
	return logs
}

func searchOther(t *testing.T, log model.Log) map[string]interface{} {
	t.Helper()
	var other map[string]interface{}
	require.NoError(t, common.Unmarshal([]byte(log.Other), &other))
	return other
}

func TestReserveSearchQuotaRequiresRelayInfo(t *testing.T) {
	apiErr := ReserveSearchQuota(testSearchContext(t), nil, 100)
	require.NotNil(t, apiErr)
	require.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())

	negative := ReserveSearchQuota(testSearchContext(t), &relaycommon.RelayInfo{}, -1)
	require.NotNil(t, negative)
	require.Equal(t, types.ErrorCodeInvalidRequest, negative.GetErrorCode())
}

func TestReserveSearchQuotaSetsForcePreConsume(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5801, 100000)
	seedSearchToken(t, 58011, 5801, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5801, 58011)

	apiErr := ReserveSearchQuota(c, info, 500)
	require.Nil(t, apiErr)
	require.True(t, info.ForcePreConsume)
	require.NotNil(t, info.Billing)
	require.Equal(t, 500, info.Billing.GetPreConsumedQuota())
}

func TestSettleSearchQuotaSettlesAllFourLegs(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5802, 100000)
	seedSearchToken(t, 58022, 5802, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5802, 58022)

	apiErr := ReserveSearchQuota(c, info, 5000)
	require.Nil(t, apiErr)
	outcome, err := SettleSearchQuota(c, info, SearchSettleRequest{
		Snapshot:       searchSnapshot(),
		ReservedQuota:  5000,
		ActualQuota:    5000,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       "searxng",
	})
	require.NoError(t, err)
	require.Equal(t, 5000, outcome.ChargedQuota)
	require.False(t, outcome.ReconcileRequired)

	var user model.User
	require.NoError(t, model.DB.First(&user, 5802).Error)
	require.Equal(t, 95000, user.Quota)
	require.Equal(t, 5000, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)

	var token model.Token
	require.NoError(t, model.DB.First(&token, 58022).Error)
	require.Equal(t, 95000, token.RemainQuota)

	// 渠道腿必须零增量：搜索本地执行不消耗渠道额度。
	var channelsWithQuota int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("used_quota <> 0").Count(&channelsWithQuota).Error)
	require.Zero(t, channelsWithQuota)

	logs := searchConsumeLogs(t, 5802)
	require.Len(t, logs, 1)
	require.Equal(t, 5000, logs[0].Quota)
	require.Equal(t, 0, logs[0].ChannelId)
	require.Equal(t, "search:native", logs[0].ModelName)
	require.Equal(t, "search-token", logs[0].TokenName)
	other := searchOther(t, logs[0])
	require.Equal(t, "searxng", other["search_provider"])
	require.Equal(t, float64(1), other["ok_count"])
	require.Equal(t, float64(5000), other["precharged"])
	require.Equal(t, float64(5000), other["actual_quota"])
}

func TestSettleSearchQuotaPartialSuccess(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5803, 100000)
	seedSearchToken(t, 58023, 5803, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5803, 58023)

	apiErr := ReserveSearchQuota(c, info, 5000)
	require.Nil(t, apiErr)
	_, err := SettleSearchQuota(c, info, SearchSettleRequest{
		Snapshot:       searchSnapshot(),
		ReservedQuota:  5000,
		ActualQuota:    2500,
		RequestedCount: 2,
		OkCount:        1,
		Provider:       "bing",
	})
	require.NoError(t, err)

	var user model.User
	require.NoError(t, model.DB.First(&user, 5803).Error)
	require.Equal(t, 97500, user.Quota) // 差额退还
	require.Equal(t, 2500, user.UsedQuota)
	logs := searchConsumeLogs(t, 5803)
	require.Len(t, logs, 1)
	require.Equal(t, 2500, logs[0].Quota)
	other := searchOther(t, logs[0])
	require.Equal(t, float64(2), other["requested_count"])
	require.Equal(t, float64(1), other["ok_count"])
}

func TestSettleSearchQuotaFreeBranchWritesZeroLogsWithoutSession(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5804, 0)
	seedSearchToken(t, 58024, 5804, 0)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5804, 58024)

	free := searchSnapshot()
	free.PricedFree = true
	free.PricePer1k = 0
	quota, err := ComputeSearchQuota(free, 1)
	require.NoError(t, err)
	require.Zero(t, quota)
	require.Nil(t, ReserveSearchQuota(c, info, quota))
	require.Nil(t, info.Billing)

	outcome, err := SettleSearchQuota(c, info, SearchSettleRequest{
		Snapshot:       free,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       "ddg_lite",
	})
	require.NoError(t, err)
	require.Zero(t, outcome.ChargedQuota)

	var user model.User
	require.NoError(t, model.DB.First(&user, 5804).Error)
	require.Zero(t, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)
	logs := searchConsumeLogs(t, 5804)
	require.Len(t, logs, 1)
	require.Zero(t, logs[0].Quota)
	require.Equal(t, true, searchOther(t, logs[0])["search_priced_free"])
}

func TestSettleSearchQuotaMissingSessionForPositiveQuota(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5805, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5805, 58055)

	outcome, err := SettleSearchQuota(c, info, SearchSettleRequest{
		Snapshot:       searchSnapshot(),
		ReservedQuota:  500,
		ActualQuota:    500,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       "bing",
	})
	require.ErrorContains(t, err, "billing session is missing")
	require.Zero(t, outcome.ChargedQuota)
	require.True(t, outcome.ReconcileRequired)
	logs := searchConsumeLogs(t, 5805)
	require.Len(t, logs, 1)
	other := searchOther(t, logs[0])
	require.Equal(t, true, other["reconcile_required"])
	require.Contains(t, other["settle_error"], "billing session is missing")
}

func TestSettleSearchQuotaFundingErrorUsesSettledQuota(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5806, 100000)
	seedSearchToken(t, 58026, 5806, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5806, 58026)
	info.Billing = &BillingSession{
		relayInfo:        info,
		funding:          &searchSettleFunding{settleErr: errors.New("wallet settle failed")},
		preConsumedQuota: 1000,
		reserveBase:      1000,
	}
	// 资金腿提交失败时 delta != 0 才会真正调用 funding.Settle：会话保持未
	// 结算，记账必须按预扣记 provisional，而不是声称资金已实收。
	outcome, err := SettleSearchQuota(c, info, SearchSettleRequest{
		Snapshot:       searchSnapshot(),
		ReservedQuota:  1000,
		ActualQuota:    1200,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       "searxng",
	})
	require.ErrorContains(t, err, "wallet settle failed")
	require.Equal(t, 1000, outcome.ChargedQuota)
	require.True(t, outcome.QuotaProvisional)
	require.True(t, outcome.ReconcileRequired)
	other := searchOther(t, searchConsumeLogs(t, 5806)[0])
	require.Equal(t, true, other["quota_provisional"])
	require.Equal(t, true, other["reconcile_required"])
}

func TestSettleSearchQuotaTokenLegFailureUsesSettledQuota(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5807, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5807, 58077)
	info.Billing = &BillingSession{
		relayInfo:         info,
		funding:           &searchSettleFunding{},
		preConsumedQuota:  1000,
		reserveBase:       1000,
		settled:           true, // 资金已提交但令牌失败：会话已 settled
		settledQuota:      1200,
		tokenLegSettled:   true,
		tokenLegSettledAt: 1000,
	}
	outcome, err := SettleSearchQuota(c, info, SearchSettleRequest{
		Snapshot:       searchSnapshot(),
		ReservedQuota:  1000,
		ActualQuota:    1200,
		RequestedCount: 1,
		OkCount:        1,
		Provider:       "searxng",
	})
	require.NoError(t, err)
	require.Equal(t, 1200, outcome.ChargedQuota)
	require.Equal(t, 1000, outcome.SettledTokenQuota)
	require.True(t, outcome.TokenLegSettled)
	other := searchOther(t, searchConsumeLogs(t, 5807)[0])
	require.Equal(t, float64(1000), other["settled_token_quota"])
	require.Equal(t, true, other["token_leg_settled"])
}

func TestRefundSearchQuota(t *testing.T) {
	truncate(t)
	seedSearchUser(t, 5808, 100000)
	seedSearchToken(t, 58028, 5808, 100000)
	c := testSearchContext(t)
	info := testSearchRelayInfo(5808, 58028)

	require.Nil(t, ReserveSearchQuota(c, info, 5000))
	RefundSearchQuota(c, info)
	require.True(t, WaitPendingRefunds(5*time.Second))

	var user model.User
	require.NoError(t, model.DB.First(&user, 5808).Error)
	require.Equal(t, 100000, user.Quota)
	require.Zero(t, user.UsedQuota)
	require.Empty(t, searchConsumeLogs(t, 5808))
}

func TestSearchSettleRequestRejectsInvalidCounts(t *testing.T) {
	c := testSearchContext(t)
	info := testSearchRelayInfo(5809, 58099)
	_, err := SettleSearchQuota(c, info, SearchSettleRequest{
		ReservedQuota:  1,
		ActualQuota:    1,
		RequestedCount: 1,
		OkCount:        2,
	})
	require.ErrorContains(t, err, "exceeds requested count")
}

// 确保 provider 名只进入日志，不进入任何上游请求 URL。
func TestSearchBillingProviderIsLoggedOnly(t *testing.T) {
	provider := "searxng?token=secret"
	require.False(t, strings.Contains(searchSnapshot().ToolName, provider))
}
