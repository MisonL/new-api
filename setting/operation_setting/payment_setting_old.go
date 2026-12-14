/**
此文件为旧版支付设置文件，如需增加新的参数、变量等，请在 payment_setting.go 中添加
This file is the old version of the payment settings file. If you need to add new parameters, variables, etc., please add them in payment_setting.go
*/

package operation_setting

import (
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
)

var PayAddress = ""
var CustomCallbackAddress = ""
var EpayId = ""
var EpayKey = ""
var Price = 7.3
var MinTopUp = 1
var USDExchangeRate = 7.3

// 出厂支付方式。只在包初始化时构造，之后不再改写。
var defaultPayMethods = []map[string]string{
	{
		"name":  "支付宝",
		"color": "rgba(var(--semi-blue-5), 1)",
		"type":  "alipay",
	},
	{
		"name":  "微信",
		"color": "rgba(var(--semi-green-5), 1)",
		"type":  "wxpay",
	},
	{
		"name":      "自定义1",
		"color":     "black",
		"type":      "custom1",
		"min_topup": "50",
	},
}

// 支付方式列表被充值页与 webhook 可用性检查无锁读取，管理端保存设置会整体
// 替换切片；直接赋值与并发读取构成数据竞争。写方解析出新切片后原子发布，
// 读者只 Load 当前指针。快照只读：需要追加时先复制（页面拼装 Stripe/Waffo
// 等开关项时尤其注意，append 会写进共享底层数组）。
var payMethods atomic.Pointer[[]map[string]string]

func init() {
	payMethods.Store(&defaultPayMethods)
}

// PayMethodsSnapshot 返回当前支付方式快照，只读。
func PayMethodsSnapshot() []map[string]string {
	pointer := payMethods.Load()
	if pointer == nil {
		return nil
	}
	return *pointer
}

// UpdatePayMethodsByJsonString replaces the payment method list.
//
// The payload is decoded first, so a malformed submission cannot leave the
// cashier with an empty list after returning an error.
func UpdatePayMethodsByJsonString(jsonString string) error {
	loaded := make([]map[string]string, 0)
	if err := common.Unmarshal([]byte(jsonString), &loaded); err != nil {
		return err
	}
	payMethods.Store(&loaded)
	return nil
}

func PayMethods2JsonString() string {
	jsonBytes, err := common.Marshal(PayMethodsSnapshot())
	if err != nil {
		return "[]"
	}
	return string(jsonBytes)
}

func ContainsPayMethod(method string) bool {
	for _, payMethod := range PayMethodsSnapshot() {
		if payMethod["type"] == method {
			return true
		}
	}
	return false
}
