package desktop

import (
	"context"
	"sync"
)

// QuitState coordinates the "hide the window" and "really quit" paths. The
// sidecar stops exactly once per quit attempt, and a canceled quit leaves the
// app able to close its window normally again.
type QuitState struct {
	mu       sync.Mutex
	quitting bool
	stop     func(context.Context)
	quit     func()
	stops    int
}

func NewQuitState(stop func(context.Context), quit func()) *QuitState {
	return &QuitState{stop: stop, quit: quit}
}

func (q *QuitState) BeginQuit() {
	q.mu.Lock()
	if q.quitting {
		q.mu.Unlock()
		return
	}
	q.quitting = true
	q.stops++
	stop := q.stop
	q.mu.Unlock()

	if stop != nil {
		ctx, cancel := context.WithTimeout(context.Background(), sidecarStopTimeout+sidecarKillTimeout)
		defer cancel()
		stop(ctx)
	}
}

func (q *QuitState) RequestQuit() {
	q.BeginQuit()
	if q.quit != nil {
		q.quit()
	}
}

func (q *QuitState) Cancel() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.quitting = false
}

func (q *QuitState) Quitting() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.quitting
}

func (q *QuitState) ShouldBlockClose() bool {
	return !q.Quitting()
}

func (q *QuitState) StopCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stops
}
