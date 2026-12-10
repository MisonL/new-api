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
