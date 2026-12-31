// 影子路由（CHANNEL_ROUTING_SHADOW_ENABLED）会用同一个 preflight 跑两遍选型：legacy
// 那遍决定真实渠道，V2 那遍只用来对比。两边都必须能分清自己是不是被采纳的那一遍，
// 否则被丢弃的那遍会替「从未被跳过的渠道」写 24h 跳过计数与请求内跳过清单，还会把
// info.LastError 覆写成自己那遍的原因（CR-RELEASE-REVIEW-2026-12-10 §P3）。
package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

func TestCandidatePreflightDiscardedEvaluationHasNoSideEffects(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)
	retry := &service.RetryParam{Ctx: ctx, Retry: constantIntPointer(0)}
	installChannelCandidatePreflight(ctx, info, retry)

	discarded := newProtocolGateChannel(990031, constant.ChannelTypeAnthropic)
	allowed, err := retry.CandidatePreflight(discarded, model.CandidateEvaluationDiscarded)
	require.NoError(t, err)
	require.False(t, allowed, "the verdict itself must not change with the evaluation kind")
	require.Empty(t, service.SnapshotResponsesChannelSkipCounts(990031),
		"a discarded evaluation must not count a channel that was never skipped")
	require.False(t, hasResponsesRoutingPreflightSkip(ctx))
	require.Nil(t, responsesRoutingTrace(ctx).PreflightSkipped)
	require.Nil(t, info.LastError, "a discarded evaluation must not replace the failure reason")
	_, recorded := common.GetContextKeyType[[]dto.ResponsesRoutingChannelSkip](
		ctx, constant.ContextKeyResponsesRoutingChannelSkips)
	require.False(t, recorded, "a discarded evaluation must not enter the request skip summary")
}

func TestCandidatePreflightAppliedEvaluationStillRecords(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)
	retry := &service.RetryParam{Ctx: ctx, Retry: constantIntPointer(0)}
	installChannelCandidatePreflight(ctx, info, retry)

	applied := newProtocolGateChannel(990032, constant.ChannelTypeAnthropic)
	allowed, err := retry.CandidatePreflight(applied, model.CandidateEvaluationApplied)
	require.NoError(t, err)
	require.False(t, allowed)
	counts := service.SnapshotResponsesChannelSkipCounts(990032)
	require.Len(t, counts, 1)
	require.NotNil(t, info.LastError)
	require.True(t, hasResponsesRoutingPreflightSkip(ctx))
	require.Len(t, responsesRoutingTrace(ctx).PreflightSkipped, 1)
}

// 记忆化按 (渠道, 重试次数) 复用结论。若两种评测共用一份缓存，先跑的影子评测会让真正
// 采纳的那一遍直接命中缓存，跳过计数就再也不写了。
func TestCandidatePreflightMemoDoesNotLetDiscardedRunPreemptAppliedRun(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)
	retry := &service.RetryParam{Ctx: ctx, Retry: constantIntPointer(0)}
	installChannelCandidatePreflight(ctx, info, retry)

	shared := newProtocolGateChannel(990033, constant.ChannelTypeAnthropic)
	allowed, err := retry.CandidatePreflight(shared, model.CandidateEvaluationDiscarded)
	require.NoError(t, err)
	require.False(t, allowed)
	require.Empty(t, service.SnapshotResponsesChannelSkipCounts(990033))

	allowed, err = retry.CandidatePreflight(shared, model.CandidateEvaluationApplied)
	require.NoError(t, err)
	require.False(t, allowed)
	require.Len(t, service.SnapshotResponsesChannelSkipCounts(990033), 1,
		"the applied run must record even when a discarded run already evaluated this channel")
	require.NotNil(t, info.LastError)
}

// 同一种评测仍按原规则复用：一次请求内同一渠道的第二次采纳评测不得重复计数。
func TestCandidatePreflightMemoStillDedupesSameKind(t *testing.T) {
	disableResponsesProtocolConversionPolicy(t)
	ctx, info := newResponsesProtocolGateContext(t, relayconstant.RelayModeResponses)
	retry := &service.RetryParam{Ctx: ctx, Retry: constantIntPointer(0)}
	installChannelCandidatePreflight(ctx, info, retry)

	shared := newProtocolGateChannel(990034, constant.ChannelTypeAnthropic)
	for i := 0; i < 2; i++ {
		allowed, err := retry.CandidatePreflight(shared, model.CandidateEvaluationApplied)
		require.NoError(t, err)
		require.False(t, allowed)
	}
	require.Len(t, service.SnapshotResponsesChannelSkipCounts(990034), 1)
	require.Len(t, responsesRoutingTrace(ctx).PreflightSkipped, 1)
}
