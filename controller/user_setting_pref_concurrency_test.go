package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 偏好保存是「读整行 → 改 setting → 写回」。若走整对象 Update，管理员在
// 两次读取之间禁用或降权用户时，调用方手里的旧 Status/Role 会被一并写回
// 数据库并重新进缓存，等于把刚做的管理操作撤销。UpdateSettingOnly 已在
// UpdateSelf 的 sidebar/language 分支使用，这两个设置端点也必须同源。

func seedSettingPrefUser(t *testing.T) *model.User {
	t.Helper()
	user := &model.User{
		Username:    "setting-pref-user",
		Password:    "password123",
		DisplayName: "setting-pref-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	require.NoError(t, model.DB.Create(user).Error)
	return user
}

// flipUserAfterNextQuery 在处理器的第一次 users 查询完成之后，模拟管理员
// 并发禁用并降权（同时推进缓存版本号，与真实管理路径一致）。用 GORM 回调
// 而不是「先改库再发请求」：后者改库发生在处理器读取之前，读到的已经是新值，
// 复现不出「读到旧行、写回旧值」的窗口。
func flipUserAfterNextQuery(t *testing.T, userId int) {
	t.Helper()
	var fired atomic.Bool
	callbackName := "test:flip_user_after_query"
	require.NoError(t, model.DB.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Table != "users" || !fired.CompareAndSwap(false, true) {
			return
		}
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", userId).Updates(map[string]interface{}{
			"status":         common.UserStatusDisabled,
			"role":           common.RoleAdminUser,
			"schema_version": 2,
		}).Error)
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove(callbackName) })
}

func TestUpdateUserSettingDoesNotRevertConcurrentStatusOrRole(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	user := seedSettingPrefUser(t)
	flipUserAfterNextQuery(t, user.Id)

	payload, err := common.Marshal(map[string]any{
		"notify_type":                    dto.NotifyTypeEmail,
		"quota_warning_threshold":        8888,
		"notification_email":             "notify@example.com",
		"accept_unset_model_ratio_model": true,
		"record_ip_log":                  true,
	})
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", user.Id)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/user/setting", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateUserSetting(ctx)

	var response updateUserSettingTestResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)

	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	require.Equal(t, common.UserStatusDisabled, stored.Status, "偏好保存不得把禁用改回启用")
	require.Equal(t, common.RoleAdminUser, stored.Role, "偏好保存不得把角色写回旧值")
	settings := stored.GetSetting()
	require.Equal(t, dto.NotifyTypeEmail, settings.NotifyType, "偏好本身必须保存成功")
	require.EqualValues(t, 8888, settings.QuotaWarningThreshold)
}

func TestUpdateSubscriptionPreferenceDoesNotRevertConcurrentStatusOrRole(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	user := seedSettingPrefUser(t)
	flipUserAfterNextQuery(t, user.Id)

	payload, err := common.Marshal(map[string]any{"billing_preference": "subscription_only"})
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", user.Id)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/subscription/preference", bytes.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateSubscriptionPreference(ctx)

	var response updateUserSettingTestResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success, response.Message)

	var stored model.User
	require.NoError(t, model.DB.First(&stored, user.Id).Error)
	require.Equal(t, common.UserStatusDisabled, stored.Status, "偏好保存不得把禁用改回启用")
	require.Equal(t, common.RoleAdminUser, stored.Role, "偏好保存不得把角色写回旧值")
	require.Equal(t, "subscription_only", stored.GetSetting().BillingPreference)
}
