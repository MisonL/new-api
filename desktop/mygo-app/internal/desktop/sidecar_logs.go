package desktop

import (
	"bytes"
	"strings"
	"sync"
)

const sidecarLogPendingLimit = 64 * 1024

// sidecarLogWriter feeds sidecar stderr into the bounded log ring as lines.
// Assigning it to exec.Cmd.Stderr lets Cmd.Wait drain the final output before
// returning, avoiding the StderrPipe/Wait race that can drop fatal lines.
type sidecarLogWriter struct {
	mu      sync.Mutex
	logs    *ringBuffer
	pending []byte
}

func newSidecarLogWriter(logs *ringBuffer) *sidecarLogWriter {
	return &sidecarLogWriter{logs: logs}
}

func (w *sidecarLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = append(w.pending, p...)
	for {
		index := bytes.IndexByte(w.pending, '\n')
		if index < 0 {
			break
		}
		w.addLine(string(w.pending[:index]))
		w.pending = w.pending[index+1:]
	}
	if len(w.pending) > sidecarLogPendingLimit {
		w.addLine(string(w.pending))
		w.pending = nil
	}
	return len(p), nil
}

func (w *sidecarLogWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.pending) > 0 {
		w.addLine(string(w.pending))
		w.pending = nil
	}
}

func (w *sidecarLogWriter) addLine(line string) {
	line = strings.TrimRight(line, "\r\n")
	if line != "" {
		w.logs.add(line)
	}
}
