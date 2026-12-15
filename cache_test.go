package pufferpanel

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func newTestCache(capacity int) *MemoryCache {
	return &MemoryCache{Buffer: make([]cacheMessage, 0), Capacity: capacity}
}

func TestMemoryCache_Write(t *testing.T) {
	tests := []struct {
		name     string
		capacity int
		writes   []string
		want     string
	}{
		{name: "empty", capacity: 10, writes: nil, want: ""},
		{name: "fits", capacity: 10, writes: []string{"abc", "def"}, want: "abcdef"},
		{name: "exactly full", capacity: 6, writes: []string{"abc", "def"}, want: "abcdef"},
		{name: "drops oldest messages", capacity: 7, writes: []string{"abc", "def", "gh"}, want: "defgh"},
		{name: "drops several messages", capacity: 5, writes: []string{"a", "b", "c", "d", "efgh"}, want: "defgh"},
		{name: "single write larger than capacity keeps its end", capacity: 4, writes: []string{"ab", "0123456789"}, want: "6789"},
		{name: "large write then small", capacity: 4, writes: []string{"0123456789", "x"}, want: "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCache(tt.capacity)
			for _, w := range tt.writes {
				n, err := c.Write([]byte(w))
				if err != nil || n != len(w) {
					t.Fatalf("Write(%q) = %d, %v", w, n, err)
				}
			}
			got, _ := c.Read()
			if string(got) != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if c.Size != len(tt.want) || c.Size > c.Capacity {
				t.Fatalf("size %d, want %d (capacity %d)", c.Size, len(tt.want), c.Capacity)
			}
		})
	}
}

func TestMemoryCache_WriteCopiesInput(t *testing.T) {
	c := newTestCache(100)
	buf := []byte("hello")
	_, _ = c.Write(buf)
	copy(buf, "XXXXX")
	if got, _ := c.Read(); string(got) != "hello" {
		t.Fatalf("got %q, the cache must not keep the caller's buffer", got)
	}
}

func TestMemoryCache_ReadFrom(t *testing.T) {
	c := newTestCache(100)
	_, _ = c.Write([]byte("old "))
	_, epoch := c.Read()
	time.Sleep(2 * time.Millisecond)
	_, _ = c.Write([]byte("new"))

	got, next := c.ReadFrom(epoch)
	if string(got) != "new" {
		t.Fatalf("got %q, want %q", got, "new")
	}
	if next < epoch {
		t.Fatalf("epoch went backwards: %d < %d", next, epoch)
	}
	if got, _ = c.ReadFrom(next); len(got) != 0 {
		t.Fatalf("got %q, want nothing", got)
	}
}

// BenchmarkMemoryCacheRead reads a full 50KB console buffer (what opening the console does).
func BenchmarkMemoryCacheRead(b *testing.B) {
	c := newTestCache(50 * 1024)
	line := []byte(strings.Repeat("x", 99) + "\n")
	for c.Size+len(line) <= c.Capacity {
		_, _ = c.Write(line)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg, _ := c.Read()
		if len(msg) != c.Size {
			b.Fatal("short read")
		}
	}
}

// BenchmarkMemoryCacheWrite is console output going into a full buffer.
func BenchmarkMemoryCacheWrite(b *testing.B) {
	c := newTestCache(50 * 1024)
	line := bytes.Repeat([]byte("x"), 100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = c.Write(line)
	}
}
