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
	// GetRequestBody 的哨兵承载；这是新哨兵唯一的真实路径。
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
	ctx.Set(common.KeyBodyStorage, &failOnSeekBodyStorage{BodyStorage: storage, failAfter: 5})
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	Relay(ctx, types.RelayFormatOpenAIResponses)

	require.Equal(t, http.StatusInsufficientStorage, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), "request body storage is unavailable")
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
