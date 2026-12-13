package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type failingSettleFunding struct{}

func (f *failingSettleFunding) Source() string       { return BillingSourceSubscription }
func (f *failingSettleFunding) PreConsume(int) error { return nil }
func (f *failingSettleFunding) Settle(int) error     { return errors.New("subscription record not found") }
func (f *failingSettleFunding) Refund() error        { return nil }

// 订阅行被管理员在请求在途时硬删（或来源结算瞬时失败）时，Settle 曾直接
// 返回，令牌腿完全跳过：令牌的预扣与实际差额永远不调整。回归点：来源
// 失败后令牌腿仍必须结算，错误照常上抛。
func TestBillingSessionSettleRunsTokenLegWhenFundingFails(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	require.NoError(t, model.DB.Create(&model.User{
		Id:       4701,
		Username: "settle-funding-error-user",
		Password: "test-password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		Id:          47011,
		UserId:      4701,
		Key:         "settle-funding-error-token",
		Name:        "settle-funding-error-token",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1000,
		Group:       "default",
	}).Error)

	info := &relaycommon.RelayInfo{
		UserId:       4701,
		TokenId:      47011,
		TokenKey:     "settle-funding-error-token",
		RequestId:    "req-settle-funding-error",
		IsPlayground: false,
	}
	session := &BillingSession{
		relayInfo:        info,
		funding:          &failingSettleFunding{},
		preConsumedQuota: 500,
	}

	err := session.Settle(700)
	require.Error(t, err, "资金来源结算错误必须上抛")

	var remain int
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", 47011).
		Select("remain_quota").Scan(&remain).Error)
	require.Equal(t, 800, remain, "来源失败后令牌腿必须照常结算（预扣 500 → 实际 700）")
}

// switchableFunding 第一次 Settle 失败、之后可切换为成功，模拟换渠道重放时
// 资金来源恢复正常。
type switchableFunding struct {
	failSettle bool
	settled    int
}

func (f *switchableFunding) Source() string       { return BillingSourceSubscription }
func (f *switchableFunding) PreConsume(int) error { return nil }
func (f *switchableFunding) Settle(delta int) error {
	if f.failSettle {
		return errors.New("subscription record not found")
	}
	f.settled += delta
	return nil
}
func (f *switchableFunding) Refund() error { return nil }

// settleFundingErrorFixture 构造「令牌已被预扣 500」的真实起点：remain 1500 → 1000。
func settleFundingErrorFixture(t *testing.T, tokenId int, key string) *relaycommon.RelayInfo {
	t.Helper()
	require.NoError(t, model.DB.Create(&model.User{
		Id:       tokenId / 10,
		Username: key + "-user",
		Password: "test-password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		Id:          tokenId,
		UserId:      tokenId / 10,
		Key:         key,
		Name:        key,
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1500,
		Group:       "default",
	}).Error)
	info := &relaycommon.RelayInfo{
		UserId:       tokenId / 10,
		TokenId:      tokenId,
		TokenKey:     key,
		RequestId:    "req-" + key,
		IsPlayground: false,
	}
	// 模拟真实预扣：令牌额度 1500 → 1000。
	require.NoError(t, model.DecreaseTokenQuota(tokenId, key, 500))
	return info
}

func tokenRemainQuota(t *testing.T, tokenId int) int {
	t.Helper()
	var remain int
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenId).
		Select("remain_quota").Scan(&remain).Error)
	return remain
}

// 资金腿失败后令牌腿已按实际用量调整（预扣 500 → 实际 700，令牌额度 1000 → 800），
// 但会话没有 settled。随后请求失败触发 Refund 时，退款必须把已应用的调整一并
// 退还：只退 reserveBase 会让用户净多付/多退 (实际用量 - 预扣) 的差额。
func TestBillingSessionRefundAccountsForTokenLegSettledBeforeFundingError(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := settleFundingErrorFixture(t, 4711, "settle-refund-token-leg")
	session := &BillingSession{
		relayInfo:        info,
		funding:          &failingSettleFunding{},
		preConsumedQuota: 500,
		reserveBase:      500,
		tokenConsumed:    500,
	}

	require.Error(t, session.Settle(700), "资金来源结算错误必须上抛")
	require.Equal(t, 800, tokenRemainQuota(t, 4711), "前置：令牌腿已结算到实际用量")

	session.Refund(c)
	require.True(t, WaitPendingRefunds(5*time.Second), "退款协程必须在超时前完成")
	require.Equal(t, 1500, tokenRemainQuota(t, 4711), "退款后令牌额度必须回到预扣前的 1500（净额归零）")
}

// 资金腿失败后允许换渠道重放，重放结束时同一会话再次 Settle。令牌腿不得把
// 同一份用量再应用一遍：第二次结算只应补「新实际额度 - 已结算基线」的差额。
func TestBillingSessionSettleRetryAfterFundingErrorAppliesOnlyDelta(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := settleFundingErrorFixture(t, 4721, "settle-retry-token-leg")
	funding := &switchableFunding{failSettle: true}
	session := &BillingSession{
		relayInfo:        info,
		funding:          funding,
		preConsumedQuota: 500,
		reserveBase:      500,
		tokenConsumed:    500,
	}

	require.Error(t, session.Settle(700), "第一次结算：资金来源失败")
	require.Equal(t, 800, tokenRemainQuota(t, 4721))

	funding.failSettle = false
	require.NoError(t, session.Settle(700), "第二次结算：来源恢复后必须成功且不重复调整令牌")

	require.Equal(t, 800, tokenRemainQuota(t, 4721), "同一实际额度重放不得二次扣减令牌")
	require.True(t, session.IsSettled())
	require.Equal(t, 700, session.SettledQuota())

	// 预消费来源结算的 Delta 只按最终额度记一次。
	require.Equal(t, 200, funding.settled)
}
