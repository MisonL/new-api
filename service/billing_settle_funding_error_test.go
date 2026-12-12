package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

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
