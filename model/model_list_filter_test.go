package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 模型列表与搜索都接受 status / sync_official 两个筛选参数，前端筛选区会
// 把「启用/禁用」「官方同步/未同步」直接传给服务端（表格是 manualFiltering，
// 客户端不会再筛一遍）。此前后端只读 keyword 与 vendor，两个筛选被静默忽略，
// 用户筛了「禁用」仍然看到启用模型，分页总数也与筛选不符。
func TestModelListFiltersAreApplied(t *testing.T) {
	previousDB := DB
	DB = openTestDB(t, &Model{})
	t.Cleanup(func() { DB = previousDB })

	rows := []*Model{
		{ModelName: "alpha-enabled-synced", Status: 1, SyncOfficial: 1},
		{ModelName: "alpha-disabled-synced", Status: 0, SyncOfficial: 1},
		{ModelName: "alpha-enabled-local", Status: 1, SyncOfficial: 0},
		{ModelName: "beta-disabled-local", Status: 0, SyncOfficial: 0},
	}
	wanted := map[string][2]int{
		"alpha-enabled-synced":   {1, 1},
		"alpha-disabled-synced":  {0, 1},
		"alpha-enabled-local":    {1, 0},
		"beta-disabled-local":    {0, 0},
	}
	for _, row := range rows {
		require.NoError(t, DB.Create(row).Error)
		// Model.Status/SyncOfficial 带 gorm `default:1`，Create 会把零值替换成
		// 默认值并写回结构体；这里按预先记录的目标值显式回写，才能造出
		// status=0 / sync_official=0 的行。
		values := wanted[row.ModelName]
		require.NoError(t, DB.Model(&Model{}).Where("id = ?", row.Id).Updates(map[string]any{
			"status":        values[0],
			"sync_official": values[1],
		}).Error)
	}

	names := func(models []*Model) []string {
		out := make([]string, 0, len(models))
		for _, m := range models {
			out = append(out, m.ModelName)
		}
		sortStrings(out)
		return out
	}

	all, total, err := ListModels(ModelListFilter{}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 4, total)
	require.Equal(t, []string{"alpha-disabled-synced", "alpha-enabled-local", "alpha-enabled-synced", "beta-disabled-local"}, names(all))

	disabled, total, err := ListModels(ModelListFilter{Status: "disabled"}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 2, total, "分页总数必须按筛选后的行数统计")
	require.Equal(t, []string{"alpha-disabled-synced", "beta-disabled-local"}, names(disabled))

	localOnly, total, err := ListModels(ModelListFilter{SyncOfficial: "no"}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Equal(t, []string{"alpha-enabled-local", "beta-disabled-local"}, names(localOnly))

	combined, total, err := ListModels(ModelListFilter{Keyword: "alpha", Status: "enabled", SyncOfficial: "yes"}, 0, 50)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, []string{"alpha-enabled-synced"}, names(combined))
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
