package perfmetrics

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
)

// runFlushTickSafely 单轮 panic 不得终结刷盘循环（gopool 只保进程不崩，
// 循环协程会静默死亡，性能指标从此不再落盘且无任何提示）。
func runFlushTickSafely(setting perf_metrics_setting.PerfMetricsSetting) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.LogError(context.Background(), fmt.Sprintf("perf metrics flush panicked: %v", recovered))
		}
	}()
	flushCompletedBuckets()
	cleanupExpiredMetrics(setting.RetentionDays)
}

func flushLoop() {
	for {
		interval := perf_metrics_setting.GetFlushIntervalMinutes()
		time.Sleep(time.Duration(interval) * time.Minute)
		setting := perf_metrics_setting.GetSetting()
		if !setting.Enabled {
			continue
		}
		runFlushTickSafely(setting)
	}
}

func flushCompletedBuckets() {
	flushBuckets(true)
}

// FlushAll 把包括当前桶在内的所有热桶写入数据库。定时循环只落已完成的桶；
// 进程关闭时当前桶没有下一次机会，不落盘就是每次重启丢掉至多一个刷盘
// 周期（默认 5 分钟）的性能样本。
func FlushAll() {
	flushBuckets(false)
}

func flushBuckets(completedOnly bool) {
	currentBucket := bucketStart(time.Now().Unix())
	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if completedOnly && k.bucketTs >= currentBucket {
			return true
		}

		bucket := value.(*atomicBucket)
		drained := bucket.drain()
		if countersEmpty(drained) {
			deleteOldEmptyBucket(k, key)
			return true
		}

		err := model.UpsertPerfMetric(&model.PerfMetric{
			ModelName:                              k.model,
			Group:                                  k.group,
			BucketTs:                               k.bucketTs,
			RequestCount:                           drained.requestCount,
			SuccessCount:                           drained.successCount,
			TotalLatencyMs:                         drained.totalLatencyMs,
			TtftSumMs:                              drained.ttftSumMs,
			TtftCount:                              drained.ttftCount,
			OutputTokens:                           drained.outputTokens,
			GenerationMs:                           drained.generationMs,
			UpstreamHeaderMs:                       drained.upstreamHeaderMs,
			UpstreamHeaderCount:                    drained.upstreamHeaderCount,
			UpstreamTtfbMs:                         drained.upstreamTtfbMs,
			UpstreamTtfbCount:                      drained.upstreamTtfbCount,
			UpstreamTotalMs:                        drained.upstreamTotalMs,
			UpstreamTotalCount:                     drained.upstreamTotalCount,
			ResponsesBootstrapRecoveryCount:        drained.responsesBootstrapRecoveryCount,
			ResponsesBootstrapRecoverySuccessCount: drained.responsesBootstrapRecoverySuccessCount,
			ResponsesBootstrapRecoveryWaitMs:       drained.responsesBootstrapRecoveryWaitMs,
		})
		if err != nil {
			bucket.addCounters(drained)
			common.SysError(fmt.Sprintf("failed to flush perf metric bucket model=%s group=%s bucket=%d: %s", k.model, k.group, k.bucketTs, err.Error()))
			return true
		}

		deleteOldEmptyBucket(k, key)
		return true
	})
}

func deleteOldEmptyBucket(k bucketKey, rawKey any) {
	if k.bucketTs < bucketStart(time.Now().Add(-24*time.Hour).Unix()) {
		hotBuckets.Delete(rawKey)
	}
}

func cleanupExpiredMetrics(retentionDays int) {
	if retentionDays <= 0 {
		return
	}
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	if err := model.DeletePerfMetricsBefore(cutoff); err != nil {
		common.SysError("failed to cleanup expired perf metrics: " + err.Error())
	}
}

func redisCounters(values map[string]string) counters {
	return counters{
		requestCount:                           parseRedisInt(values["req"]),
		successCount:                           parseRedisInt(values["ok"]),
		totalLatencyMs:                         parseRedisInt(values["lat"]),
		ttftSumMs:                              parseRedisInt(values["ttft"]),
		ttftCount:                              parseRedisInt(values["ttft_n"]),
		outputTokens:                           parseRedisInt(values["out"]),
		generationMs:                           parseRedisInt(values["gen_ms"]),
		upstreamHeaderMs:                       parseRedisInt(values["up_hdr"]),
		upstreamHeaderCount:                    parseRedisInt(values["up_hdr_n"]),
		upstreamTtfbMs:                         parseRedisInt(values["up_ttfb"]),
		upstreamTtfbCount:                      parseRedisInt(values["up_ttfb_n"]),
		upstreamTotalMs:                        parseRedisInt(values["up_total"]),
		upstreamTotalCount:                     parseRedisInt(values["up_total_n"]),
		responsesBootstrapRecoveryCount:        parseRedisInt(values["rb"]),
		responsesBootstrapRecoverySuccessCount: parseRedisInt(values["rb_ok"]),
		responsesBootstrapRecoveryWaitMs:       parseRedisInt(values["rb_wait"]),
	}
}

func parseRedisInt(value string) int64 {
	if value == "" {
		return 0
	}
	parsed, _ := strconv.ParseInt(value, 10, 64)
	return parsed
}
