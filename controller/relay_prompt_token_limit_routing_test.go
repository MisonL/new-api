// CR-RELEASE-REVIEW-2026-12-10 §P3 记的「max_prompt_tokens 无路由层集成测试」：此前
// 只有判定函数本身与"同一请求不重复计数"两组用例，没有一条从 getChannel 选路循环走通
// 「限额候选被跳过 → 由下一个渠道接手 → 不消耗重试预算」。
package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGetChannelSkipsCappedCandidateWithoutSpendingRetry(t *testing.T) {
	db := setupChannelControllerTestDB(t)

	weight := uint(1)
	cappedPriority := int64(20)
	plainPriority := int64(1)
	capped := &model.Channel{
		Id:       20810,
		Name:     "prompt-capped",
		Key:      "sk-prompt-capped",
		Type:     constant.ChannelTypeOpenAI,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   "gpt-5.5",
		Priority: &cappedPriority,
		Weight:   &weight,
	}
	capped.SetOtherSettings(dto.ChannelOtherSettings{MaxPromptTokens: 100})
	plain := &model.Channel{
		Id:       20811,
		Name:     "no-cap",
		Key:      "sk-no-cap",
		Type:     constant.ChannelTypeOpenAI,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   "gpt-5.5",
		Priority: &plainPriority,
		Weight:   &weight,
	}
	for _, channel := range []*model.Channel{capped, plain} {
		require.NoError(t, db.Create(channel).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     "gpt-5.5",
			ChannelId: channel.Id,
			Enabled:   true,
			Priority:  channel.Priority,
			Weight:    *channel.Weight,
		}).Error)
	}

	ctx, _ := gin.CreateTestContext(nil)
	info := &relaycommon.RelayInfo{
		TokenGroup:      "default",
		UsingGroup:      "default",
		UserGroup:       "default",
		OriginModelName: "gpt-5.5",
	}
	info.SetEstimatePromptTokens(250)
	info.SetBaselineEstimatePromptTokens(250)

	retry := &service.RetryParam{
		Ctx:        ctx,
		TokenGroup: "default",
		ModelName:  "gpt-5.5",
		Retry:      common.GetPointer(0),
	}
	channel, apiErr := getChannel(ctx, info, retry)
	require.Nil(t, apiErr)
	require.NotNil(t, channel)
	require.Equal(t, plain.Id, channel.Id, "限额候选必须被跳过，由无上限渠道接手")
	require.Zero(t, retry.GetRetry(), "限额跳过按排除候选处理，不得占用重试次数")

	counts := service.SnapshotResponsesChannelSkipCounts(capped.Id)
	require.Len(t, counts, 1)
	require.Equal(t, "max_prompt_tokens_exceeded", counts[0].Reason)
}
