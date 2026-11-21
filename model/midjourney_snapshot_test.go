package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 终态退款失败时靠 RestoreSnapshot 把任务 CAS 回退到转换前状态。守卫必须
// 只命中仍处于终态的行，避免覆盖其他进程已经写入的新状态。
func TestMidjourneyRestoreSnapshotCAS(t *testing.T) {
	origDB := DB
	DB = openTestDB(t, &Midjourney{})
	t.Cleanup(func() { DB = origDB })

	record := &Midjourney{MjId: "mj-snap", Status: "IN_PROGRESS", Progress: "40%", Quota: 25000, StartTime: 10}
	require.NoError(t, DB.Create(record).Error)
	// 同状态的其他任务：回退只允许命中本行，不能按 status 批量改写。
	other := &Midjourney{MjId: "mj-snap-other", Status: "IN_PROGRESS", Progress: "70%", Quota: 9000, StartTime: 20}
	require.NoError(t, DB.Create(other).Error)

	loaded := &Midjourney{}
	require.NoError(t, DB.First(loaded, record.Id).Error)
	snap := loaded.Snapshot()
	require.Equal(t, "IN_PROGRESS", snap.Status)

	// 进入终态。
	loaded.Status = "FAILURE"
	loaded.Progress = "100%"
	loaded.FailReason = "构图失败"
	won, err := loaded.UpdateWithStatus("IN_PROGRESS")
	require.NoError(t, err)
	require.True(t, won)

	// 以错误的 fromStatus 回退必须失败。
	won, err = loaded.RestoreSnapshot("IN_PROGRESS", snap)
	require.NoError(t, err)
	require.False(t, won, "回退必须 CAS 守卫当前终态")

	// 以终态回退：生命周期字段恢复到快照。
	won, err = loaded.RestoreSnapshot("FAILURE", snap)
	require.NoError(t, err)
	require.True(t, won)

	var reloaded Midjourney
	require.NoError(t, DB.First(&reloaded, record.Id).Error)
	require.Equal(t, "IN_PROGRESS", reloaded.Status)
	require.Equal(t, "40%", reloaded.Progress)
	require.Empty(t, reloaded.FailReason)

	var untouched Midjourney
	require.NoError(t, DB.First(&untouched, other.Id).Error)
	require.Equal(t, "IN_PROGRESS", untouched.Status)
	require.Equal(t, "70%", untouched.Progress, "回退不得改写同状态的其他任务")
	require.Equal(t, 9000, untouched.Quota)
	require.Equal(t, int64(20), untouched.StartTime)
}
