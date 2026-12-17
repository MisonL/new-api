package relay

import (
	"testing"

	hostdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
)

// Midjourney 提交是否计费此前只看 HTTP 状态码。上游以 200 返回 code=24
// （敏感词）、23（队列已满）时照样扣费，而这条路径不经过 BillingSession，
// 没有任何退款入口。现在计费条件是「被上游受理」：code==1（含 21 归一化
// 出的 1），且不在不可扣费的动作列表中。
func TestMidjourneySubmitChargeConditionRequiresAcceptedCode(t *testing.T) {
	if !midjourneySubmitShouldCharge(true, 1) {
		t.Fatalf("code 1（提交成功）必须计费")
	}
	for _, rejected := range []int{21, 22, 23, 24, 0} {
		if midjourneySubmitShouldCharge(true, rejected) {
			t.Fatalf("未被归一化为 1 的 code %d 不得计费", rejected)
		}
	}
	if midjourneySubmitShouldCharge(false, 1) {
		t.Fatalf("不可扣费动作即便上游返回 1 也不得计费")
	}
}

// code 21 携带 image/status 时归一并落到任务行；缺少字段时保持 21，
// 从而不满足计费条件。
func TestApplyMidjourneyExistingTaskResultOnlyBillsCompleteCode21(t *testing.T) {
	complete := &hostdto.MidjourneyResponse{
		Code: 21,
		Properties: map[string]interface{}{
			"imageUrl": "https://cdn.example/a.png",
			"status":   "SUCCESS",
		},
	}
	row := &model.Midjourney{}
	applyMidjourneyExistingTaskResult(complete, row)
	if complete.Code != 1 {
		t.Fatalf("带完整字段的 code 21 必须归一化为 1，得到 %d", complete.Code)
	}
	if row.ImageUrl != "https://cdn.example/a.png" || row.Status != "SUCCESS" || row.Progress != "100%" {
		t.Fatalf("归一时必须把图片与状态写到任务行，得到 %+v", row)
	}

	partial := &hostdto.MidjourneyResponse{Code: 21, Properties: map[string]interface{}{"status": "PENDING"}}
	partialRow := &model.Midjourney{}
	applyMidjourneyExistingTaskResult(partial, partialRow)
	if partial.Code != 21 {
		t.Fatalf("缺少 imageUrl 的 code 21 不得归一化，得到 %d", partial.Code)
	}
	if partialRow.Status != "" {
		t.Fatalf("不完整的 code 21 不得改写任务行，得到 %q", partialRow.Status)
	}

	// 其它 code 一律不动。
	other := &hostdto.MidjourneyResponse{Code: 22, Properties: complete.Properties}
	applyMidjourneyExistingTaskResult(other, &model.Midjourney{})
	if other.Code != 22 {
		t.Fatalf("code 22 不得被改写，得到 %d", other.Code)
	}
}
