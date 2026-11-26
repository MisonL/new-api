package common

import "sync/atomic"

// AtomicFlag is a process-wide boolean switch that admins update at runtime
// through option writes while request goroutines read it. Plain bool globals
// race on that pattern (confirmed with -race); migrating them to this type is
// done in batches, see docs/reviews/CR-RUNTIME-FLAG-RACES-2026-11-26.md.
type AtomicFlag struct {
	value atomic.Bool
}

func NewAtomicFlag(initial bool) *AtomicFlag {
	flag := &AtomicFlag{}
	flag.value.Store(initial)
	return flag
}

func (f *AtomicFlag) Load() bool {
	if f == nil {
		return false
	}
	return f.value.Load()
}

func (f *AtomicFlag) Store(value bool) {
	if f == nil {
		return
	}
	f.value.Store(value)
}
