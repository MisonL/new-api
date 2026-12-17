package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// 上游模型同步此前分两次提交：先写 channels.models/settings，再事务外重建能力
// 表。第二步失败（或进程在两步之间退出）时，models 已含新模型而能力表仍是
// 旧集合，下一轮巡检用已更新的 models 计算差集，pendingAdd 为空，新模型
// 永远拿不到路由能力。两步必须在同一个事务里：能力表重建失败时 models 回滚。
func TestUpdateChannelUpstreamModelSettingsRollsBackModelsWhenAbilitiesFail(t *testing.T) {
	db := setupHeaderPolicyControllerTestDB(t, &model.Channel{}, &model.Ability{})
	// UpdateAbilities 会读用户分组，行为断言不依赖具体值。

	channel := &model.Channel{
		Type:   1,
		Name:   "upstream-sync-tx",
		Key:    "sk-test",
		Status: 1,
		Models: "gpt-4",
	}
	if err := db.Create(channel).Error; err != nil {
		t.Fatalf("failed to create channel: %v", err)
	}

	// 让能力表重建失败：ability 表被删掉后，UpdateAbilities 在事务内查询即报错。
	if err := db.Migrator().DropTable(&model.Ability{}); err != nil {
		t.Fatalf("failed to drop ability table: %v", err)
	}

	settings := dto.ChannelOtherSettings{}
	channel.Models = "gpt-4,gpt-5"
	err := updateChannelUpstreamModelSettings(channel, settings, true)
	if err == nil {
		t.Fatalf("a failing ability rebuild must surface as an error")
	}

	var stored model.Channel
	if err := model.DB.First(&stored, channel.Id).Error; err != nil {
		t.Fatalf("failed to reload channel: %v", err)
	}
	if stored.Models != "gpt-4" {
		t.Fatalf("models update must roll back together with the ability rebuild: got %q", stored.Models)
	}
}
