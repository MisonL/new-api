// 影子对比会跑两遍选型：legacy 那遍的结论决定真实渠道，V2 那遍只用于差异日志。
// preflight 必须收到自己那遍的评测类别，否则被丢弃的那遍无法抑制请求内副作用。
package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestShadowRoutingMarksV2EvaluationAsDiscarded(t *testing.T) {
	prepareChannelCacheTest(t)

	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	previousGroupModelRouteHelperEnabled := common.GroupModelRouteHelperEnabled
	common.MemoryCacheEnabled = false
	common.GroupModelRouteHelperEnabled = false
	t.Setenv("CHANNEL_ROUTING_V2_ENABLED", "false")
	t.Setenv("CHANNEL_ROUTING_SHADOW_ENABLED", "true")
	t.Cleanup(func() {
		common.MemoryCacheEnabled = previousMemoryCacheEnabled
		common.GroupModelRouteHelperEnabled = previousGroupModelRouteHelperEnabled
	})

	priority := int64(10)
	weight := uint(1)
	routeWeight := uint(RouteWeightTotalBPS)
	channel := &Channel{
		Id:       90531,
		Name:     "shadow-evaluation-kind",
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   "shadow-evaluation-kind-model",
		Priority: &priority,
		Weight:   &weight,
	}
	require.NoError(t, DB.Create(channel).Error)
	require.NoError(t, DB.Create(&Ability{
		Group:                    "default",
		Model:                    "shadow-evaluation-kind-model",
		ChannelId:                channel.Id,
		Enabled:                  true,
		Priority:                 &priority,
		Weight:                   weight,
		RoutePriority:            &priority,
		RouteWeightBPS:           &routeWeight,
		RoutePriorityConfigured:  true,
		RouteWeightBPSConfigured: true,
	}).Error)

	var kinds []CandidateEvaluation
	selected, err := GetRandomSatisfiedChannelWithOptions(
		"default",
		"shadow-evaluation-kind-model",
		0,
		nil,
		SatisfiedChannelSelectionOptions{
			Diagnostics: &dto.ChannelRouteSelectionDiagnostics{},
			CandidatePreflight: func(_ *Channel, evaluation CandidateEvaluation) (bool, error) {
				kinds = append(kinds, evaluation)
				return true, nil
			},
		},
	)
	require.NoError(t, err)
	require.NotNil(t, selected)
	require.Equal(t, []CandidateEvaluation{CandidateEvaluationApplied, CandidateEvaluationDiscarded}, kinds,
		"legacy 那遍必须标为被采纳，影子 V2 那遍必须标为被丢弃")
}

// 关掉影子开关后只剩一遍选型，且那遍是被采纳的。
func TestNonShadowRoutingEvaluatesOnlyAppliedKind(t *testing.T) {
	prepareChannelCacheTest(t)

	previousMemoryCacheEnabled := common.MemoryCacheEnabled
	previousGroupModelRouteHelperEnabled := common.GroupModelRouteHelperEnabled
	common.MemoryCacheEnabled = false
	common.GroupModelRouteHelperEnabled = false
	t.Setenv("CHANNEL_ROUTING_V2_ENABLED", "false")
	t.Setenv("CHANNEL_ROUTING_SHADOW_ENABLED", "false")
	t.Cleanup(func() {
		common.MemoryCacheEnabled = previousMemoryCacheEnabled
		common.GroupModelRouteHelperEnabled = previousGroupModelRouteHelperEnabled
	})

	priority := int64(10)
	weight := uint(1)
	channel := &Channel{
		Id:       90532,
		Name:     "single-evaluation-kind",
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   "single-evaluation-kind-model",
		Priority: &priority,
		Weight:   &weight,
	}
	require.NoError(t, DB.Create(channel).Error)
	require.NoError(t, DB.Create(&Ability{
		Group:     "default",
		Model:     "single-evaluation-kind-model",
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  &priority,
		Weight:    weight,
	}).Error)

	var kinds []CandidateEvaluation
	selected, err := GetRandomSatisfiedChannelWithOptions(
		"default",
		"single-evaluation-kind-model",
		0,
		nil,
		SatisfiedChannelSelectionOptions{
			CandidatePreflight: func(_ *Channel, evaluation CandidateEvaluation) (bool, error) {
				kinds = append(kinds, evaluation)
				return true, nil
			},
		},
	)
	require.NoError(t, err)
	require.NotNil(t, selected)
	require.Equal(t, []CandidateEvaluation{CandidateEvaluationApplied}, kinds)
}
