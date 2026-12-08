package app

import (
	"io"
	"strings"
	"sync"
)

type boundedLogBuffer struct {
	mu       sync.Mutex
	lines    []string
	pending  string
	maxLines int
}

func newBoundedLogBuffer(maxLines int) *boundedLogBuffer {
	if maxLines < 1 {
		maxLines = 500
	}
	return &boundedLogBuffer{maxLines: maxLines}
}

func (b *boundedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.pending += string(p)
	for {
		i := strings.IndexByte(b.pending, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(b.pending[:i])
		b.pending = b.pending[i+1:]
		if len(line) > 4096 {
			line = line[:4096] + "…"
		}
		if line != "" {
			b.lines = append(b.lines, line)
			if len(b.lines) > b.maxLines {
				copy(b.lines, b.lines[len(b.lines)-b.maxLines:])
				b.lines = b.lines[:b.maxLines]
			}
		}
	}
	if len(b.pending) > 4096 {
		b.pending = b.pending[:4096]
	}
	return len(p), nil
}

var processLogBuffer = newBoundedLogBuffer(500)

// LogWriter returns the bounded in-memory destination for the S5M process logger.
// Keep stdout as a separate logger destination so Docker/S6 log collection remains intact.
func LogWriter() io.Writer {
	return processLogBuffer
}

// RecentLogs returns the most recent process log lines. The buffer is intentionally
// bounded and is reset when the S5M management process restarts.
func RecentLogs(limit int) string {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	processLogBuffer.mu.Lock()
	defer processLogBuffer.mu.Unlock()
	start := len(processLogBuffer.lines) - limit
	if start < 0 {
		start = 0
	}
	return strings.Join(processLogBuffer.lines[start:], "\n")
}
