package service

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// responsesSkipCounterWindowHours bounds how far back skip counts are kept.
const responsesSkipCounterWindowHours = 24

// ResponsesChannelSkipCount is one aggregated preflight skip counter row.
type ResponsesChannelSkipCount struct {
	Reason string
	Count  int64
}

type responsesSkipCounterKey struct {
	channelID int
	reason    string
}

// responsesSkipMetricsNow is replaceable in tests.
var responsesSkipMetricsNow = time.Now

var responsesSkipCounters = struct {
	sync.Mutex
	buckets       map[responsesSkipCounterKey]map[int64]int64 // hour epoch -> count
	lastPruneHour int64                                       // hour epoch of the last write-path prune
}{buckets: make(map[responsesSkipCounterKey]map[int64]int64)}

// RecordResponsesRoutingChannelSkip aggregates one preflight channel skip.
// Counters are process-local: multi-instance deployments only see the skips
// handled by the instance answering the read, which the admin endpoint labels.
func RecordResponsesRoutingChannelSkip(channelID int, reason string) {
	reason = strings.TrimSpace(reason)
	if channelID <= 0 || reason == "" {
		return
	}
	hour := responsesSkipMetricsNow().UTC().Truncate(time.Hour).Unix()
	cutoff := hour - int64(responsesSkipCounterWindowHours-1)*3600

	responsesSkipCounters.Lock()
	defer responsesSkipCounters.Unlock()
	key := responsesSkipCounterKey{channelID: channelID, reason: reason}
	hours := responsesSkipCounters.buckets[key]
	if hours == nil {
		hours = make(map[int64]int64, responsesSkipCounterWindowHours)
		responsesSkipCounters.buckets[key] = hours
	}
	hours[hour]++
	// Reclaim expired buckets for every key, not only the one being written:
	// channels that stop being skipped (or are deleted) would otherwise keep
	// their keys forever. Writes are hot, so the full scan runs at most once
	// per hour; expired buckets never leak into reported counts because both
	// paths filter by cutoff, they only linger in memory until the next prune.
	if hour > responsesSkipCounters.lastPruneHour {
		pruneResponsesSkipBucketsLocked(cutoff)
		responsesSkipCounters.lastPruneHour = hour
	}
}

// pruneResponsesSkipBucketsLocked drops hour buckets older than the window and
// removes keys that no longer hold any bucket. Callers must hold the lock.
func pruneResponsesSkipBucketsLocked(cutoff int64) {
	for key, hours := range responsesSkipCounters.buckets {
		for h := range hours {
			if h < cutoff {
				delete(hours, h)
			}
		}
		if len(hours) == 0 {
			delete(responsesSkipCounters.buckets, key)
		}
	}
}

// SnapshotResponsesChannelSkipCounts returns the last-24h skip counts for one
// channel, ordered by count descending and reason ascending.
func SnapshotResponsesChannelSkipCounts(channelID int) []ResponsesChannelSkipCount {
	if channelID <= 0 {
		return nil
	}
	nowHour := responsesSkipMetricsNow().UTC().Truncate(time.Hour).Unix()
	cutoff := nowHour - int64(responsesSkipCounterWindowHours-1)*3600

	responsesSkipCounters.Lock()
	defer responsesSkipCounters.Unlock()
	// Reads reclaim expired state as well, so an instance that only serves
	// capability lookups still garbage-collects stale counters.
	pruneResponsesSkipBucketsLocked(cutoff)
	counts := make([]ResponsesChannelSkipCount, 0, 4)
	for key, hours := range responsesSkipCounters.buckets {
		if key.channelID != channelID {
			continue
		}
		var total int64
		for h, count := range hours {
			if h >= cutoff {
				total += count
			}
		}
		if total > 0 {
			counts = append(counts, ResponsesChannelSkipCount{Reason: key.reason, Count: total})
		}
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].Count != counts[j].Count {
			return counts[i].Count > counts[j].Count
		}
		return counts[i].Reason < counts[j].Reason
	})
	return counts
}
