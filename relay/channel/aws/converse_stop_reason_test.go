package aws

import (
	"testing"

	bedrocktypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/stretchr/testify/require"
)

// StopReason 是开放枚举，AWS 新增取值时终止帧已经带着完整内容到达。
// 未知取值必须映射成终止原因，而不是让整条流以 502 收尾。
func TestConverseStopReasonUnmappedValueDoesNotFailStream(t *testing.T) {
	unmapped := bedrocktypes.StopReason("guardrail_threshold")

	openAI, err := converseStopReasonToOpenAI(unmapped)
	require.NoError(t, err, "an unmapped stop reason must not fail an already-delivered stream")
	require.Equal(t, "stop", openAI)

	claude, err := converseStopReasonToClaude(unmapped)
	require.NoError(t, err, "an unmapped stop reason must not truncate a Claude stream")
	require.Equal(t, "end_turn", claude)
}

// 已知的失败形态仍然要报错：畸形输出不能被伪装成正常结束。
func TestConverseStopReasonMalformedOutputStillFails(t *testing.T) {
	_, err := converseStopReasonToOpenAI(bedrocktypes.StopReasonMalformedModelOutput)
	require.Error(t, err)
	_, err = converseStopReasonToClaude(bedrocktypes.StopReasonMalformedModelOutput)
	require.Error(t, err)
}
