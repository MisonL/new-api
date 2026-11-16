package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 固定取「id 最小的 N 条未完成」时，一批永远无法结束的行（例如渠道持续出错）
// 会永久占满窗口，id 更大的新任务永远轮不到、一直停在排队状态。轮询改用
// id 游标翻页后，窗口必须能越过这些行继续向后推进。
func TestGetUnfinishMidjourneyTasksAfterIDWalksPastStuckWindow(t *testing.T) {
	db := openTestDB(t, &Midjourney{})
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	insert := func(mjId, status string) {
		require.NoError(t, db.Exec(
			"INSERT INTO midjourneys (mj_id, status, progress, submit_time, private_data) VALUES (?, ?, ?, ?, ?)",
			mjId, status, "10%", int64(1), "{}",
		).Error)
	}
	for _, id := range []string{"stuck-1", "stuck-2", "stuck-3"} {
		insert(id, "IN_PROGRESS")
	}
	insert("done", "SUCCESS")
	insert("new-1", "NOT_START")
	insert("new-2", "SUBMITTED")

	first, err := GetUnfinishTasksAfterIDWithError(0, 3)
	require.NoError(t, err)
	require.Len(t, first, 3, "first window is full of the stuck rows")
	require.Equal(t, "stuck-3", first[2].MjId)

	second, err := GetUnfinishTasksAfterIDWithError(int64(first[2].Id), 3)
	require.NoError(t, err)
	require.Len(t, second, 2, "the cursor must reach tasks behind the stuck window and skip terminal rows")
	require.Equal(t, []string{"new-1", "new-2"}, []string{second[0].MjId, second[1].MjId})
}
