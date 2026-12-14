package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// GetAllTokens 此前用 `total, _ := model.CountUserTokens(userId)` 吞掉计数
// 错误：DB 抖动时接口仍 success=true、total=0，前端分页显示 0 条，而取数
// 查询可能正常返回若干行。计数失败必须让接口明确失败。
func TestGetAllTokensPropagatesCountError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}))

	const userId = 4521
	require.NoError(t, db.Create(&model.User{
		Id:       userId,
		Username: "token-list-count-user",
		Password: "test-password",
		Quota:    0,
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Token{
		Id:          4521,
		UserId:      userId,
		Key:         "token-list-count-key",
		Name:        "token-list-count-key",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 0,
		Group:       "default",
	}).Error)

	// 只让聚合计数（dest 为 *int64）失败，列表取数保持正常，才能证明错误
	// 此前是被吞掉而不是取数提前返回。
	const callbackName = "test:fail_token_count"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "tokens" {
			return
		}
		if _, isAggregate := tx.Statement.Dest.(*int64); isAggregate {
			tx.AddError(errors.New("injected token count failure"))
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(callbackName) })

	// 先证明注入生效，否则断言可能因注入未命中而空过。
	var probe int64
	require.Error(t, db.Model(&model.Token{}).Count(&probe).Error, "计数注入未生效")
	var rows []model.Token
	require.NoError(t, db.Where("user_id = ?", userId).Find(&rows).Error, "取数不受注入影响")
	require.Len(t, rows, 1)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/token/?p=1&page_size=10", nil)
	ctx.Set("id", userId)

	GetAllTokens(ctx)

	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.False(t, response.Success, "计数失败必须让接口明确失败，不能 success=true/total=0")
	require.NotEmpty(t, response.Message)
}
