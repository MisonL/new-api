package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// failOnSeekBodyStorage lets request validation consume a reusable body while
// making the later per-channel body preparation fail. This covers the local
// failure boundary between selecting a channel and sending an upstream call.
type failOnSeekBodyStorage struct {
	common.BodyStorage
	seekCount int
	failAfter int
}

func (s *failOnSeekBodyStorage) Seek(offset int64, whence int) (int64, error) {
	s.seekCount++
	if s.seekCount > s.failAfter {
		return 0, errors.New("body storage seek failed for test")
	}
	return s.BodyStorage.Seek(offset, whence)
}

func TestRelayBodyPreparationFailureDoesNotRecordUsedChannel(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)
	first, _ := seedResponsesReadBodyRetryChannels(t, db, "http://127.0.0.1:9", "http://127.0.0.1:10")

	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), visibleResponsesReadBodyRetryRequest())
	storage, err := common.CreateBodyStorage([]byte(visibleResponsesReadBodyRetryRequest()))
	require.NoError(t, err)
	ctx.Set(common.KeyBodyStorage, &failOnSeekBodyStorage{BodyStorage: storage, failAfter: 2})
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	Relay(ctx, types.RelayFormatOpenAIResponses)

	// 已缓存 storage 的 Seek 失败属服务端存储故障（带 ErrRequestBodyStorageUnavailable）：
	// 入口按 507 返回固定文案，不再是客户端 400。
	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable")
	require.Empty(t, ctx.GetStringSlice("use_channel"))
}

// 直接调用 controller.Relay（前面没有 Distribute 的清洗）时，body 缓存故障同样按 507
// 返回固定文案：错误原文（可能带缓存文件绝对路径）只进服务端日志。
func TestRelayMapsBodyStorageFailureTo507WithoutLeakingPath(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)
	first, _ := seedResponsesReadBodyRetryChannels(t, db, "http://127.0.0.1:9", "http://127.0.0.1:10")

	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), visibleResponsesReadBodyRetryRequest())
	storage, err := common.CreateBodyStorage([]byte(visibleResponsesReadBodyRetryRequest()))
	require.NoError(t, err)
	ctx.Set(common.KeyBodyStorage, &failOnSeekBodyStorage{BodyStorage: storage, failAfter: 0})
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable", "507 必须回固定文案")
	require.NotContains(t, recorder.Body.String(), "body storage seek failed for test", "底层错误原文不得回显给客户端")
	require.Empty(t, ctx.GetStringSlice("use_channel"))
}

func TestRelayMapsNonJSONCachedStorageFailureTo507(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)
	first, _ := seedResponsesReadBodyRetryChannels(t, db, "http://127.0.0.1:9", "http://127.0.0.1:10")

	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), visibleResponsesReadBodyRetryRequest())
	storage, err := common.CreateBodyStorage([]byte(visibleResponsesReadBodyRetryRequest()))
	require.NoError(t, err)
	// 缺省/非 JSON 的 Content-Type 会让清洗整段跳过，缓存 storage 的失败只能由
	// GetRequestBody 的 Seek 包装承载；新哨兵另有 4 个产生点（UnmarshalBodyReusable 的
	// 解码前/解码后 Seek、缓存读回、复位 Seek），由
	// common 包的 TestUnmarshalBodyReusableStorageFailuresKeepSentinel 逐处钉住。
	ctx.Request.Header.Set("Content-Type", "text/plain")
	ctx.Set(common.KeyBodyStorage, &failOnSeekBodyStorage{BodyStorage: storage, failAfter: 0})
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable")
	require.NotContains(t, recorder.Body.String(), "body storage seek failed for test")
	require.Empty(t, ctx.GetStringSlice("use_channel"))
}

func TestRelayMapsChannelLoopBodyStorageFailureTo507(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	configureResponsesReadBodyRetryRelay(t)
	first, _ := seedResponsesReadBodyRetryChannels(t, db, "http://127.0.0.1:9", "http://127.0.0.1:10")

	ctx, recorder := newResponsesReadBodyRetryContext(t, first, context.Background(), visibleResponsesReadBodyRetryRequest())
	storage, err := common.CreateBodyStorage([]byte(visibleResponsesReadBodyRetryRequest()))
	require.NoError(t, err)
	// 选渠前的读取（清洗 + 协议解码）要能过，失败发生在通道循环取 body 的那一次 Seek。
	// 前 5 次 Seek 的归属（第 17 轮探针记录）：#1-#3 在 SanitizeJSONRequestBody，
	// #4-#5 在 UnmarshalBodyReusable；#6 才是通道循环里的 common.GetBodyStorage。
	traced := &failOnSeekBodyStorage{BodyStorage: storage, failAfter: 5}
	ctx.Set(common.KeyBodyStorage, traced)
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable")
	// 钉住命中的是通道循环里的 site2（选渠之后取 body 的那次 Seek 失败），而不是
	// 选渠前的 site1：两者返回同样的 507 文案，前置阶段增减一次 Seek 时 failAfter: 5
	// 会静默滑到 site1 而照样绿。路由轨迹只在进入通道循环后才记录尝试。
	trace, ok := common.GetContextKeyType[*dto.ResponsesRoutingTrace](ctx, constant.ContextKeyResponsesRoutingTrace)
	require.True(t, ok && trace != nil, "失败发生在通道循环时应有路由轨迹")
	require.Len(t, trace.AttemptedChannels, 1, "应在选到通道、进入通道循环后才失败")
	require.Equal(t, first.Id, trace.AttemptedChannels[0].ChannelID)
	require.Equal(t, 6, traced.seekCount, "失败必须落在第 6 次 Seek，也就是通道循环那一次")
	require.Empty(t, ctx.GetStringSlice("use_channel"))
}

func TestRelayTaskMapsBodyStorageFailureTo507(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	priority := int64(10)
	weight := uint(1)
	channel := &model.Channel{
		Id:       90513,
		Name:     "task-storage-failure",
		Key:      "sk-task-storage-failure",
		Type:     constant.ChannelTypeOpenAI,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   "sora-2",
		Priority: &priority,
		Weight:   &weight,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "sora-2",
		ChannelId: channel.Id,
		Enabled:   true,
		Priority:  channel.Priority,
		Weight:    *channel.Weight,
	}).Error)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1/videos",
		strings.NewReader(`{"model":"sora-2","prompt":"test"}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("relay_mode", relayconstant.RelayModeVideoSubmit)
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "sora-2")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyUserId, 1)
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, channel, "sora-2"))
	storage, err := common.CreateBodyStorage([]byte(`{"model":"sora-2","prompt":"test"}`))
	require.NoError(t, err)
	ctx.Set(common.KeyBodyStorage, &failOnSeekBodyStorage{BodyStorage: storage, failAfter: 0})
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	RelayTask(ctx)

	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable")
	require.NotContains(t, recorder.Body.String(), "body storage seek failed for test")
}
