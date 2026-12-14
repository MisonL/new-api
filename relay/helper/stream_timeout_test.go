package helper

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
)

func TestStreamingTimeoutDurationFallsBackToDefault(t *testing.T) {
	old := constant.StreamingTimeout
	t.Cleanup(func() { constant.StreamingTimeout = old })

	constant.StreamingTimeout = 0
	if got := StreamingTimeoutDuration(); got != DefaultStreamingTimeout {
		t.Fatalf("StreamingTimeout=0 produced %v, want %v", got, DefaultStreamingTimeout)
	}

	constant.StreamingTimeout = 42
	if got := StreamingTimeoutDuration(); got != 42*time.Second {
		t.Fatalf("StreamingTimeout=42 produced %v, want 42s", got)
	}
}
