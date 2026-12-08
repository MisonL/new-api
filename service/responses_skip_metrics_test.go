package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestResponsesSkipCountersAggregatePerChannelAndWindow(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	originalNow := responsesSkipMetricsNow
	responsesSkipMetricsNow = func() time.Time { return base }
	t.Cleanup(func() { responsesSkipMetricsNow = originalNow })

	RecordResponsesRoutingChannelSkip(9901, "unsupported_encrypted_reasoning_replay")
	RecordResponsesRoutingChannelSkip(9901, "unsupported_encrypted_reasoning_replay")
	RecordResponsesRoutingChannelSkip(9901, "unsupported_compaction")
	RecordResponsesRoutingChannelSkip(9902, "unsupported_encrypted_reasoning_replay")

	counts := SnapshotResponsesChannelSkipCounts(9901)
	require.Len(t, counts, 2)
	require.Equal(t, "unsupported_encrypted_reasoning_replay", counts[0].Reason)
	require.Equal(t, int64(2), counts[0].Count)
	require.Equal(t, "unsupported_compaction", counts[1].Reason)
	require.Equal(t, int64(1), counts[1].Count)

	other := SnapshotResponsesChannelSkipCounts(9902)
	require.Len(t, other, 1)
	require.Equal(t, int64(1), other[0].Count)
}

func TestResponsesSkipCountersExpireOutsideWindow(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	originalNow := responsesSkipMetricsNow
	current := base
	responsesSkipMetricsNow = func() time.Time { return current }
	t.Cleanup(func() { responsesSkipMetricsNow = originalNow })

	RecordResponsesRoutingChannelSkip(9903, "unsupported_encrypted_reasoning_replay")

	// Same-window read still sees the increment.
	current = base.Add(2 * time.Hour)
	require.Len(t, SnapshotResponsesChannelSkipCounts(9903), 1)

	// A 23h-old bucket is still inside the 24h window.
	current = base.Add(23 * time.Hour)
	RecordResponsesRoutingChannelSkip(9903, "unsupported_encrypted_reasoning_replay")
	counts := SnapshotResponsesChannelSkipCounts(9903)
	require.Len(t, counts, 1)
	require.Equal(t, int64(2), counts[0].Count, "buckets inside the window must be summed")

	// Another 24h jump prunes the remaining bucket entirely.
	current = base.Add(47 * time.Hour)
	RecordResponsesRoutingChannelSkip(9903, "unsupported_compaction")
	counts = SnapshotResponsesChannelSkipCounts(9903)
	require.Len(t, counts, 1)
	require.Equal(t, "unsupported_compaction", counts[0].Reason)
	require.Equal(t, int64(1), counts[0].Count)
}

func TestResponsesSkipCountersIgnoreInvalidInput(t *testing.T) {
	RecordResponsesRoutingChannelSkip(0, "x")
	RecordResponsesRoutingChannelSkip(9904, "   ")
	require.Empty(t, SnapshotResponsesChannelSkipCounts(9904))
	require.Empty(t, SnapshotResponsesChannelSkipCounts(0))
}
