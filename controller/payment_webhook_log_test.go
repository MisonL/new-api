package controller

import (
	"os"
	"regexp"
	"testing"
)

// 支付回调由匿名请求触发（body 上限 512KB），失败时会把 body 写进日志。
// 回调体里可能带支付平台生成的 customer 信息、卡摘要或其它可关联字段，
// 因此必须与其它日志一样脱敏并截断，而不是整段原样落盘。
func TestPaymentWebhookBodyLogsAreMaskedAndBounded(t *testing.T) {
	raw := regexp.MustCompile(`body=%q"[^\n]*,\s*string\((\w+)\)\)\)`)
	files := []string{"topup_creem.go", "topup_stripe.go", "topup_waffo_pancake.go"}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if raw.Match(src) {
			t.Fatalf("%s still logs the raw webhook body", file)
		}
	}
}

// Waffo 与易支付的回调此前在验签之前就把整份正文/参数写进日志：匿名请求
// 反复送错误签名即可放大磁盘写入，合法载荷也会未经确认原样留档。这两个文件
// 不允许再把 bodyStr/params 原文交给日志，只允许摘要（字节数 + 哈希）或参数名。
func TestWaffoAndEpayWebhookLogsDoNotPersistRawPayload(t *testing.T) {
	patterns := map[string]*regexp.Regexp{
		"topup_waffo.go": regexp.MustCompile(`body=%q"[^\n]*(bodyStr)`),
		"topup.go":       regexp.MustCompile(`params=%q"[^\n]*GetJsonString\(params\)`),
	}
	for file, pattern := range patterns {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if loc := pattern.Find(src); loc != nil {
			t.Fatalf("%s still logs the raw webhook payload: %s", file, loc)
		}
	}
}

func TestWebhookBodySummaryOmitsPayload(t *testing.T) {
	body := []byte(`{"card":"4111111111111111","customer":"cus_secret"}`)
	summary := webhookBodySummary(body)
	if len(summary) == 0 {
		t.Fatal("summary must not be empty")
	}
	if regexp.MustCompile(`4111|cus_secret`).MatchString(summary) {
		t.Fatalf("summary must not contain payload content: %s", summary)
	}
	if !regexp.MustCompile(`^body_bytes=\d+ body_sha256=[0-9a-f]{12}$`).MatchString(summary) {
		t.Fatalf("unexpected summary shape: %s", summary)
	}
}
