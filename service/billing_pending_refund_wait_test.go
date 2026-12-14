package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// blockingRefundFunding 让退款停在 Refund() 里，直到测试放行。
type blockingRefundFunding struct {
	started  chan struct{}
	released chan struct{}
}

func (f *blockingRefundFunding) Source() string       { return BillingSourceWallet }
func (f *blockingRefundFunding) PreConsume(int) error { return nil }
func (f *blockingRefundFunding) Settle(int) error     { return nil }
func (f *blockingRefundFunding) Refund() error {
	close(f.started)
	<-f.released
	return nil
}

// 退款在 gopool 上异步执行，会用到进程级数据库句柄。等待接口必须：
// 退款未完成时超时返回 false，完成后返回 true；测试清理依赖它避免
// 把退款写到下一个测试的库。
func TestWaitPendingRefundsBlocksUntilScheduledRefundFinishes(t *testing.T) {
	db := setupBillingRollbackLogTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 42, Username: "pending-refund", Quota: 0}).Error)

	funding := &blockingRefundFunding{started: make(chan struct{}), released: make(chan struct{})}
	info := &relaycommon.RelayInfo{
		UserId:       42,
		RequestId:    "req-pending-refund",
		IsPlayground: true,
	}
	session := &BillingSession{
		relayInfo:        info,
		funding:          funding,
		preConsumedQuota: 500,
		tokenConsumed:    500,
	}

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	session.Refund(c)

	<-funding.started
	require.False(t, WaitPendingRefunds(30*time.Millisecond), "退款未完成时等待必须超时返回 false")

	close(funding.released)
	require.True(t, WaitPendingRefunds(2*time.Second), "退款完成后等待必须返回 true")
}

// 超时等待不能留下挂起的 waiter：同步原语必须允许"超时后继续调度下一轮
// 并再次等待"。sync.WaitGroup 在超时后会因为复用而 panic。
func TestWaitPendingRefundsIsReusableAfterTimeout(t *testing.T) {
	release := make(chan struct{})
	beginPendingRefund()
	go func() {
		<-release
		endPendingRefund()
	}()
	require.False(t, WaitPendingRefunds(20*time.Millisecond), "退款未完成时等待必须超时返回 false")
	close(release)

	for i := 0; i < 200; i++ {
		beginPendingRefund()
		endPendingRefund()
		require.True(t, WaitPendingRefunds(2*time.Second), "第 %d 轮等待必须返回 true", i)
	}
}
