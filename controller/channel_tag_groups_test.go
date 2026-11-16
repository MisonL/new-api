package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 按标签批量编辑会整列覆盖 group。表单回填的必须是该标签下所有渠道共同的
// 分组（交集），否则操作员只勾新增分组时其余分组会被静默删除。
func TestGetTagGroupsReturnsSharedGroupsAcrossTag(t *testing.T) {
	db := setupChannelControllerTestDB(t)

	tagBatch, tagOther := "batch", "other"
	channels := []model.Channel{
		{Name: "a", Tag: &tagBatch, Group: "default,vip"},
		{Name: "b", Tag: &tagBatch, Group: "vip,default,svip"},
		{Name: "c", Tag: &tagBatch, Group: "vip"},
		{Name: "d", Tag: &tagOther, Group: "default"},
	}
	for i := range channels {
		require.NoError(t, db.Create(&channels[i]).Error)
	}

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/tag/groups?tag=batch", nil)
	GetTagGroups(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool     `json:"success"`
		Data    []string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.Equal(t, []string{"vip"}, payload.Data, "only groups present on every tagged channel are shared")
}
