package controller

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 超时清扫把 MJ 任务标成 FAILURE 后才退款；退款写库失败时如果保留终态，
// 任务不再被未完成查询选中，退款永久丢失。必须 CAS 回退到清扫前状态，
// 让下一轮清扫重试，并记录有上限的重试次数。
func TestMidjourneyPollingFailureRevertsWhenRefundFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Midjourney{}))
	require.NoError(t, db.Create(&model.User{
		Id:       4901,
		Username: "mj-refund-revert-user",
		Password: "test-password",
		Quota:    0,
	}).Error)

	task := &model.Midjourney{
		UserId:     4901,
		MjId:       "mj-refund-revert",
		Action:     "IMAGINE",
		Code:       1,
		Status:     "IN_PROGRESS",
		Progress:   "40%",
		Quota:      25000,
		ChannelId:  4901,
		SubmitTime: 1,
	}
	require.NoError(t, db.Create(task).Error)

	const callbackName = "test:fail_refund_user_update"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected refund failure"))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })

	// 先证明注入生效。
	require.Error(t, db.Model(&model.User{}).Where("id = ?", 4901).Update("quota", gorm.Expr("quota + 1")).Error)

	won, err := markMidjourneyTaskPollingFailure(task, "任务超时")
	require.NoError(t, err)
	require.True(t, won, "清扫自身成功进入终态，但退款失败会触发回退")

	require.NoError(t, db.Callback().Update().Remove(callbackName))

	var reloaded model.Midjourney
	require.NoError(t, db.First(&reloaded, task.Id).Error)
	require.Equal(t, "IN_PROGRESS", reloaded.Status,
		"退款失败必须回退终态，任务要能被下一轮清扫重新选中")
	require.Equal(t, "40%", reloaded.Progress)
	require.Empty(t, reloaded.FailReason)
	require.Equal(t, 1, reloaded.PrivateData.BillingRetryCount, "回退必须记录重试次数（有上限）")

	var chargedUser model.User
	require.NoError(t, db.First(&chargedUser, 4901).Error)
	require.Zero(t, chargedUser.Quota, "退款失败时不得留下任何资金变动")
}
