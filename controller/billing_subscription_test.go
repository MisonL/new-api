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

// GetSubscription must not let a failed quota lookup be masked by the following
// successful used-quota lookup: the handler has to surface the first error.
func TestGetSubscriptionSurfacesUserQuotaError(t *testing.T) {
	db := setupChannelControllerTestDB(t)

	// users 表缺少 quota 列但保留 used_quota 与软删除列：GetUserQuota 必然报错，
	// 而 GetUserUsedQuota 正常返回，正好复现“后一次查询覆盖前一次错误”的分支。
	require.NoError(t, db.Migrator().DropTable(&model.User{}))
	require.NoError(t, db.Exec("CREATE TABLE users (id INTEGER, used_quota INTEGER DEFAULT 0, deleted_at TIMESTAMP)").Error)

	previousDisplay := common.DisplayTokenStatEnabled
	common.DisplayTokenStatEnabled = false
	t.Cleanup(func() { common.DisplayTokenStatEnabled = previousDisplay })

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/subscription", nil)
	ctx.Set("id", 424242)

	GetSubscription(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var body map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	require.NotNil(t, body["error"], "quota 查询失败必须返回错误，不能被 used_quota 的成功结果掩盖")
}
