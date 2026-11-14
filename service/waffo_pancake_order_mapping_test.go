package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Waffo Pancake 的 checkout 会话由服务端生成 orderId，webhook 携带的是这个
// 外部 orderId，而不是本地 trade_no。创建会话后必须持久化两者映射，
// 否则回调查不到订单，已付款的充值永远不会入账。
func TestResolveWaffoPancakeTradeNoUsesPersistedExternalOrderID(t *testing.T) {
	truncate(t)

	const (
		localTradeNo  = "wp-local-0001"
		externalOrder = "ord_provider_0001"
	)
	topUp := &model.TopUp{
		UserId:          1,
		Amount:          1000,
		Money:           1,
		TradeNo:         localTradeNo,
		PaymentMethod:   model.PaymentMethodWaffoPancake,
		PaymentProvider: model.PaymentProviderWaffoPancake,
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, model.DB.Create(topUp).Error)
	require.NoError(t, model.UpdateTopUpExternalOrderID(localTradeNo, externalOrder))

	event := &waffoPancakeWebhookEvent{
		Data: waffoPancakeWebhookData{OrderID: externalOrder},
	}
	tradeNo, err := ResolveWaffoPancakeTradeNo(event)
	require.NoError(t, err, "webhook 携带外部 orderId 时必须能解析出本地 trade_no")
	require.Equal(t, localTradeNo, tradeNo)
}

// 兼容 orderId 恰好等于本地 trade_no 的历史行为，未知订单仍必须报错。
func TestResolveWaffoPancakeTradeNoFallsBackAndRejectsUnknown(t *testing.T) {
	truncate(t)

	const localTradeNo = "wp-local-0002"
	topUp := &model.TopUp{
		UserId:          2,
		Amount:          500,
		Money:           0.5,
		TradeNo:         localTradeNo,
		PaymentMethod:   model.PaymentMethodWaffoPancake,
		PaymentProvider: model.PaymentProviderWaffoPancake,
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, model.DB.Create(topUp).Error)

	tradeNo, err := ResolveWaffoPancakeTradeNo(&waffoPancakeWebhookEvent{
		Data: waffoPancakeWebhookData{OrderID: localTradeNo},
	})
	require.NoError(t, err)
	require.Equal(t, localTradeNo, tradeNo)

	_, err = ResolveWaffoPancakeTradeNo(&waffoPancakeWebhookEvent{
		Data: waffoPancakeWebhookData{OrderID: "ord_unknown"},
	})
	require.Error(t, err, "未知订单必须报错，不能静默当成已处理")
}
