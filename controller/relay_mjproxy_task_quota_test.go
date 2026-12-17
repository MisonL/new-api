package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type midjourneyImagineProbe struct {
	db           *gorm.DB
	recorder     *httptest.ResponseRecorder
	userId       int
	initialQuota int
}

// runMidjourneyProbe 以真实 RelayMidjourney 控制器发起一次 Midjourney 提交：
// 假上游返回 upstreamBody，渠道、用户、令牌都落真实 DB。
func runMidjourneyProbe(t *testing.T, index int, path string, requestBody string, modelName string, upstreamBody string, beforeRequest func(db *gorm.DB)) *midjourneyImagineProbe {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}, &model.Midjourney{}, &model.QuotaRefundRecord{}))

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(upstreamBody))
	}))
	t.Cleanup(upstream.Close)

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
		Models:   modelName,
		BaseURL:  &upstream.URL,
		Priority: &priority,
		Weight:   &weight,
		AutoBan:  &autoBan,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     modelName,
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)

	userId := 4410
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
		path,
		strings.NewReader(requestBody),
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
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, modelName))

	if beforeRequest != nil {
		beforeRequest(db)
	}
	RelayMidjourney(ctx)

	return &midjourneyImagineProbe{db: db, recorder: recorder, userId: userId, initialQuota: initialQuota}
}

func (p *midjourneyImagineProbe) tasks(t *testing.T) []model.Midjourney {
	t.Helper()
	var tasks []model.Midjourney
	require.NoError(t, p.db.Where("user_id = ?", p.userId).Find(&tasks).Error)
	return tasks
}

func (p *midjourneyImagineProbe) chargedLogs(t *testing.T) []model.Log {
	t.Helper()
	var logs []model.Log
	require.NoError(t, p.db.Where("type = ? AND quota > 0", model.LogTypeConsume).Find(&logs).Error)
	return logs
}

func (p *midjourneyImagineProbe) remainingQuota(t *testing.T) int {
	t.Helper()
	var remainingQuota int
	require.NoError(t, p.db.Model(&model.User{}).Where("id = ?", p.userId).Select("quota").Scan(&remainingQuota).Error)
	return remainingQuota
}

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
			probe := runMidjourneyProbe(t, index, "/mj/submit/imagine",
				`{"prompt":"a small cat"}`, "mj_imagine", tt.upstreamRes, nil)

			require.Equal(t, http.StatusOK, probe.recorder.Code,
				"上游 200 必须透传给客户端: %s", probe.recorder.Body.String())

			tasks := probe.tasks(t)
			require.Len(t, tasks, 1, "每次提交必须落一条任务行")
			chargedLogs := probe.chargedLogs(t)

			if tt.wantCharge {
				require.Len(t, chargedLogs, 1, "计费的提交必须有且仅有一条消费日志")
				require.Greater(t, chargedLogs[0].Quota, 0)
				require.Equal(t, chargedLogs[0].Quota, tasks[0].Quota,
					"任务行 Quota 必须等于实际扣费额度")
				require.Equal(t, probe.initialQuota-chargedLogs[0].Quota, probe.remainingQuota(t),
					"钱包扣减必须与消费日志的额度一致")
			} else {
				require.Empty(t, chargedLogs, "未受理/未归一化的提交不得计费")
				require.Zero(t, tasks[0].Quota,
					"未扣费的提交不得留下可退款金额，否则失败退款会凭空加额度")
				require.Equal(t, probe.initialQuota, probe.remainingQuota(t), "未计费时钱包不得变动")
			}
		})
	}
}

// 扣费（PostConsumeQuota）失败时任务行不得留下可退款金额：否则任务随后
// 失败/超时，退款路径会给从未扣过费的钱包和令牌凭空加额度。失败本身必须
// 按结算失败约定落进消费日志的 other 字段，供对账。
func TestMidjourneySubmitClearsRefundableQuotaWhenDebitFails(t *testing.T) {
	const callbackName = "test:fail_user_quota_debit"
	probe := runMidjourneyProbe(t, 9, "/mj/submit/imagine",
		`{"prompt":"a small cat"}`, "mj_imagine",
		`{"code":1,"description":"提交成功","result":"mj-debit-fail"}`, func(db *gorm.DB) {
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
				if tx.Statement != nil && tx.Statement.Table == "users" {
					tx.AddError(errors.New("injected user quota debit failure"))
				}
			}))
			t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })
		})

	require.Equal(t, http.StatusBadRequest, probe.recorder.Code, "扣费失败必须让客户端看到失败，不能按成功返回: %s", probe.recorder.Body.String())

	tasks := probe.tasks(t)
	require.Len(t, tasks, 1, "扣费失败的提交仍要落任务行")
	require.Zero(t, tasks[0].Quota, "扣费失败的任务行不得留下可退款金额")

	var logs []model.Log
	require.NoError(t, probe.db.Where("type = ?", model.LogTypeConsume).Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Contains(t, logs[0].Other, "settle_error", "扣费失败必须记进消费日志的 other 字段")
	require.Equal(t, probe.initialQuota, probe.remainingQuota(t), "扣费失败时钱包不得变动")
}

// swap_face 提交的任务行 Quota 同样决定异步失败退款额，必须以实际扣费
// 结果为准：扣费失败时清零，成功时等于价格；不再依赖响应码推断。
func TestSwapFaceTaskRowQuotaMatchesChargeDecision(t *testing.T) {
	const swapPath = "/mj/insight-face/swap"
	const swapBody = `{"sourceBase64":"source-image","targetBase64":"target-image"}`
	const accepted = `{"code":1,"description":"提交成功","result":"mj-swap"}`

	t.Run("charged", func(t *testing.T) {
		probe := runMidjourneyProbe(t, 11, swapPath, swapBody, "swap_face", accepted, nil)

		require.Equal(t, http.StatusOK, probe.recorder.Code, probe.recorder.Body.String())
		tasks := probe.tasks(t)
		require.Len(t, tasks, 1)
		chargedLogs := probe.chargedLogs(t)
		require.Len(t, chargedLogs, 1, "swap_face 提交成功必须计费")
		require.Equal(t, chargedLogs[0].Quota, tasks[0].Quota)
		require.Equal(t, probe.initialQuota-chargedLogs[0].Quota, probe.remainingQuota(t))
	})

	t.Run("debit failed", func(t *testing.T) {
		const callbackName = "test:fail_swap_face_debit"
		probe := runMidjourneyProbe(t, 12, swapPath, swapBody, "swap_face", accepted, func(db *gorm.DB) {
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
				if tx.Statement != nil && tx.Statement.Table == "users" {
					tx.AddError(errors.New("injected swap face debit failure"))
				}
			}))
			t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })
		})

		require.Equal(t, http.StatusBadRequest, probe.recorder.Code, "扣费失败必须让客户端看到失败，不能按成功返回: %s", probe.recorder.Body.String())
		tasks := probe.tasks(t)
		require.Len(t, tasks, 1)
		require.Zero(t, tasks[0].Quota, "扣费失败的 swap_face 任务行不得留下可退款金额")

		var logs []model.Log
		require.NoError(t, probe.db.Where("type = ?", model.LogTypeConsume).Find(&logs).Error)
		require.Len(t, logs, 1)
		require.Contains(t, logs[0].Other, "settle_error")
		require.Equal(t, probe.initialQuota, probe.remainingQuota(t))
	})
}

// 上游已受理、扣费成功，但任务行落库失败时，异步失败/超时退款按任务行
// 执行，那笔钱没有任何回退入口。提交路径必须在返回错误前同步退还，否则
// 用户为一条不存在的任务付了全款。
func TestMidjourneySubmitRefundsWhenTaskInsertFails(t *testing.T) {
	const callbackName = "test:fail_midjourney_insert"
	probe := runMidjourneyProbe(t, 13, "/mj/submit/imagine",
		`{"prompt":"a small cat"}`, "mj_imagine",
		`{"code":1,"description":"提交成功","result":"mj-insert-fail"}`, func(db *gorm.DB) {
			require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
				if tx.Statement != nil && tx.Statement.Table == "midjourneys" {
					tx.AddError(errors.New("injected midjourney insert failure"))
				}
			}))
			t.Cleanup(func() { _ = db.Callback().Create().Remove(callbackName) })
		})

	require.Equal(t, http.StatusBadRequest, probe.recorder.Code)
	require.Contains(t, probe.recorder.Body.String(), "insert_midjourney_task_failed")

	require.Empty(t, probe.tasks(t), "任务行落库失败不得残留")
	require.Equal(t, probe.initialQuota, probe.remainingQuota(t),
		"任务行不存在时扣费必须同步退还，钱包净变动为 0")

	var logs []model.Log
	require.NoError(t, probe.db.Where("type IN ?", []int{model.LogTypeConsume, model.LogTypeRefund}).Order("id ASC").Find(&logs).Error)
	require.Len(t, logs, 2, "扣费与退还各留一条日志")
	require.Equal(t, model.LogTypeConsume, logs[0].Type)
	require.Equal(t, model.LogTypeRefund, logs[1].Type)
	require.Equal(t, logs[0].Quota, logs[1].Quota)
	require.Contains(t, logs[1].Other, "insert_midjourney_task_failed")
}
