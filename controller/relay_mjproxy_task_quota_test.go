package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Midjourney 提交路径的任务行 Quota 会被异步失败/超时退款当作退款额
// （service.RefundMidjourneyTaskQuota 只检查 task.Quota > 0，可退款码包含
// 21/22）。该字段必须与「这次提交是否真的扣过费」完全一致：
//   - code 22（排队中）：不扣费，任务行 Quota 必须为 0；
//   - code 21 缺 imageUrl/status（不归一化为 1）：不扣费，Quota 必须为 0；
//   - code 1，以及带 imageUrl+status 被归一化为 1 的 21：扣费，Quota 为价格。
//
// 回归点：任务行的 Quota 曾在 code 21 -> 1 归一化之前按原始 code 计算，
// 未扣费的失败任务行留下整笔金额，失败退款会凭空给钱包和令牌加额度。
func TestMidjourneySubmitTaskRowQuotaMatchesChargeDecision(t *testing.T) {
	tests := []struct {
		name        string
		upstreamRes string
		wantCharge  bool
	}{
		{
			name:        "submitted",
			upstreamRes: `{"code":1,"description":"提交成功","result":"mj-submitted"}`,
			wantCharge:  true,
		},
		{
			name:        "queued",
			upstreamRes: `{"code":22,"description":"排队中","result":"mj-queued","properties":{"numberOfQueues":1}}`,
			wantCharge:  false,
		},
		{
			name:        "existing without result",
			upstreamRes: `{"code":21,"description":"任务已存在","result":"mj-existing","properties":{"status":"PENDING"}}`,
			wantCharge:  false,
		},
		{
			name:        "existing with result",
			upstreamRes: `{"code":21,"description":"任务已存在","result":"mj-existing-done","properties":{"status":"SUCCESS","imageUrl":"https://example.test/x.png"}}`,
			wantCharge:  true,
		},
	}

	for index, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			db := setupChannelControllerTestDB(t)
			require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}, &model.Midjourney{}))

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.upstreamRes))
			}))
			defer upstream.Close()

			priority := int64(10)
			weight := uint(1)
			autoBan := 0
			channel := &model.Channel{
				Id:       4400 + index,
				Name:     fmt.Sprintf("mj-quota-%d", index),
				Key:      fmt.Sprintf("test-key-%d", index),
				Type:     constant.ChannelTypeMidjourney,
				Status:   common.ChannelStatusEnabled,
				Group:    "default",
				Models:   "mj_imagine",
				BaseURL:  &upstream.URL,
				Priority: &priority,
				Weight:   &weight,
				AutoBan:  &autoBan,
			}
			require.NoError(t, db.Create(channel).Error)
			require.NoError(t, db.Create(&model.Ability{
				Group:     "default",
				Model:     "mj_imagine",
				ChannelId: channel.Id,
				Enabled:   true,
				Priority:  channel.Priority,
				Weight:    *channel.Weight,
			}).Error)

			const userId = 4410
			initialQuota := 1_000_000
			require.NoError(t, db.Create(&model.User{
				Id:       userId,
				Username: fmt.Sprintf("mj-quota-user-%d", index),
				Password: "test-password",
				Quota:    initialQuota,
				Group:    "default",
				Status:   common.UserStatusEnabled,
			}).Error)
			require.NoError(t, db.Create(&model.Token{
				Id:          4410 + index,
				UserId:      userId,
				Key:         fmt.Sprintf("mj-quota-token-%d", index),
				Name:        fmt.Sprintf("mj-quota-token-%d", index),
				Status:      common.TokenStatusEnabled,
				ExpiredTime: -1,
				RemainQuota: initialQuota,
				Group:       "default",
			}).Error)

			previousFetchSetting := *system_setting.GetFetchSetting()
			system_setting.GetFetchSetting().EnableSSRFProtection = false
			service.InitHttpClient()
			t.Cleanup(func() {
				*system_setting.GetFetchSetting() = previousFetchSetting
				service.InitHttpClient()
			})

			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(
				http.MethodPost,
				"/mj/submit/imagine",
				strings.NewReader(`{"prompt":"a small cat"}`),
			)
			ctx.Request.Header.Set("Content-Type", "application/json")
			common.SetContextKey(ctx, constant.ContextKeyUserId, userId)
			common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
			common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
			common.SetContextKey(ctx, constant.ContextKeyTokenId, 4410+index)
			common.SetContextKey(ctx, constant.ContextKeyTokenKey, fmt.Sprintf("mj-quota-token-%d", index))
			common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{
				AcceptUnsetRatioModel: true,
				BillingPreference:     "wallet_only",
			})
			require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, "mj_imagine"))

			RelayMidjourney(ctx)

			require.Equal(t, http.StatusOK, recorder.Code, "上游 200 必须透传给客户端: %s", recorder.Body.String())

			var tasks []model.Midjourney
			require.NoError(t, db.Where("user_id = ?", userId).Find(&tasks).Error)
			require.Len(t, tasks, 1, "每次提交必须落一条任务行")

			var chargedLogs []model.Log
			require.NoError(t, db.Where("type = ? AND quota > 0", model.LogTypeConsume).Find(&chargedLogs).Error)

			var remainingQuota int
			require.NoError(t, db.Model(&model.User{}).Where("id = ?", userId).Select("quota").Scan(&remainingQuota).Error)

			if tt.wantCharge {
				require.Len(t, chargedLogs, 1, "计费的提交必须有且仅有一条消费日志")
				require.Greater(t, chargedLogs[0].Quota, 0)
				require.Equal(t, chargedLogs[0].Quota, tasks[0].Quota,
					"任务行 Quota 必须等于实际扣费额度")
				require.Equal(t, initialQuota-chargedLogs[0].Quota, remainingQuota,
					"钱包扣减必须与消费日志的额度一致")
			} else {
				require.Empty(t, chargedLogs, "未受理/未归一化的提交不得计费")
				require.Zero(t, tasks[0].Quota,
					"未扣费的提交不得留下可退款金额，否则失败退款会凭空加额度")
				require.Equal(t, initialQuota, remainingQuota, "未计费时钱包不得变动")
			}
		})
	}
}