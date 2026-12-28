package controller

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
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
