package app

import (
	"strings"
	"testing"
)

func TestBoundedLogBufferRetainsOnlyNewestLines(t *testing.T) {
	buffer := newBoundedLogBuffer(3)
	_, _ = buffer.Write([]byte("one\ntwo\nthree\nfour\n"))
	buffer.mu.Lock()
	got := strings.Join(buffer.lines, ",")
	buffer.mu.Unlock()
	if got != "two,three,four" {
		t.Fatalf("buffer lines = %q, want newest three lines", got)
	}
}

func TestBoundedLogBufferCapsUnterminatedLine(t *testing.T) {
	buffer := newBoundedLogBuffer(2)
	_, _ = buffer.Write([]byte(strings.Repeat("x", 5000)))
	if len(buffer.pending) != 4096 {
		t.Fatalf("pending line length = %d, want 4096", len(buffer.pending))
	}
}
