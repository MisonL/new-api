package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Counters for channels that stop being skipped must be reclaimed globally;
// pruning only the key being written keeps stale keys alive forever.
func TestResponsesSkipCountersReclaimExpiredKeys(t *testing.T) {
	responsesSkipCounters.Lock()
	responsesSkipCounters.buckets = make(map[responsesSkipCounterKey]map[int64]int64)
	responsesSkipCounters.lastPruneHour = 0
	responsesSkipCounters.Unlock()

	base := time.Now().UTC()
	responsesSkipMetricsNow = func() time.Time { return base }
	t.Cleanup(func() { responsesSkipMetricsNow = time.Now })

	RecordResponsesRoutingChannelSkip(6001, "stale_reason")
	require.Len(t, SnapshotResponsesChannelSkipCounts(6001), 1)

	// A day and a half later the old key must be gone, even though no write
	// ever targets it again.
	later := base.Add(36 * time.Hour)
	responsesSkipMetricsNow = func() time.Time { return later }
	RecordResponsesRoutingChannelSkip(6002, "fresh_reason")

	require.Empty(t, SnapshotResponsesChannelSkipCounts(6001))

	responsesSkipCounters.Lock()
	_, staleKeyExists := responsesSkipCounters.buckets[responsesSkipCounterKey{channelID: 6001, reason: "stale_reason"}]
	responsesSkipCounters.Unlock()
	require.False(t, staleKeyExists, "expired counter keys must be reclaimed")
	require.Len(t, SnapshotResponsesChannelSkipCounts(6002), 1)
}

// The write path is hot, so the full reclaim scan must run at most once per
// hour; expired buckets are filtered from reads in any case, and the (rare)
// read path still reclaims them eagerly.
func TestResponsesSkipCounterPruneRunsAtMostOncePerHour(t *testing.T) {
	responsesSkipCounters.Lock()
	responsesSkipCounters.buckets = make(map[responsesSkipCounterKey]map[int64]int64)
	responsesSkipCounters.lastPruneHour = 0
	responsesSkipCounters.Unlock()

	base := time.Now().UTC()
	responsesSkipMetricsNow = func() time.Time { return base }
	t.Cleanup(func() { responsesSkipMetricsNow = time.Now })

	// The first write of the hour runs the scan.
	RecordResponsesRoutingChannelSkip(6101, "hot_path")

	// Plant a bucket outside the retention window, as if time had passed
	// without a prune: a same-hour write must leave it in place.
	staleHour := base.Truncate(time.Hour).Unix() - int64(responsesSkipCounterWindowHours+1)*3600
	plantedKey := responsesSkipCounterKey{channelID: 6102, reason: "planted"}
	responsesSkipCounters.Lock()
	responsesSkipCounters.buckets[plantedKey] = map[int64]int64{staleHour: 1}
	responsesSkipCounters.Unlock()

	RecordResponsesRoutingChannelSkip(6101, "hot_path")

	responsesSkipCounters.Lock()
	_, plantedExists := responsesSkipCounters.buckets[plantedKey]
	responsesSkipCounters.Unlock()
	require.True(t, plantedExists, "same-hour writes must not run the full prune scan")

	// The planted bucket is expired, so reads never surface it; the read path
	// still reclaims it.
	require.Empty(t, SnapshotResponsesChannelSkipCounts(6102))
	responsesSkipCounters.Lock()
	_, plantedExists = responsesSkipCounters.buckets[plantedKey]
	responsesSkipCounters.Unlock()
	require.False(t, plantedExists, "the read path must reclaim expired buckets")
}
