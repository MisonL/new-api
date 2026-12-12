package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ambiguousPreConsumeFunding struct{}

func (f *ambiguousPreConsumeFunding) Source() string       { return BillingSourceWallet }
func (f *ambiguousPreConsumeFunding) PreConsume(int) error { return errors.New("driver: bad connection") }
func (f *ambiguousPreConsumeFunding) Settle(int) error     { return nil }
func (f *ambiguousPreConsumeFunding) Refund() error        { return nil }

// 钱包初始预扣没有幂等账本：连接类错误的结果不确定（提交回执可能丢失），
// 不能盲目补退，此时必须落一条带 requestId 的持久化对账记录。
// 确定性失败（余额不足等）不得刷这类记录。
func TestPreConsumeAmbiguousFundingErrorWritesReconciliationLog(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		UserId:       4801,
		TokenId:      48011,
		RequestId:    "req-preconsume-ambiguous",
		IsPlayground: true,
	}
	session := &BillingSession{relayInfo: info, funding: &ambiguousPreConsumeFunding{}}
	err := session.preConsume(c, 300)
	require.Error(t, err)

	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ? AND content LIKE ?", model.LogTypeError, "%preconsume_ambiguous%").Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Contains(t, logs[0].Content, "req-preconsume-ambiguous")
	require.Contains(t, logs[0].Content, "source=preconsume_ambiguous:wallet")
}

type insufficientQuotaFunding struct{}

func (f *insufficientQuotaFunding) Source() string       { return BillingSourceWallet }
func (f *insufficientQuotaFunding) PreConsume(int) error { return model.ErrUserQuotaInsufficient }
func (f *insufficientQuotaFunding) Settle(int) error     { return nil }
func (f *insufficientQuotaFunding) Refund() error        { return nil }

// 确定性失败（余额不足）说明扣减未发生：不得写对账记录，否则错误日志被
// 正常的额度拒绝刷屏。
func TestPreConsumeDeterministicFailureDoesNotWriteReconciliationLog(t *testing.T) {
	truncate(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{UserId: 4802, TokenId: 48021, RequestId: "req-preconsume-insufficient", IsPlayground: true}
	session := &BillingSession{relayInfo: info, funding: &insufficientQuotaFunding{}}
	err := session.preConsume(c, 300)
	require.Error(t, err)

	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("type = ? AND content LIKE ?", model.LogTypeError, "%preconsume_ambiguous%").Find(&logs).Error)
	require.Empty(t, logs)
}
