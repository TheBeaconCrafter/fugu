package beaconlabs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMojangNames(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "069a79f444e94726a5befca90e38aaf5":
			_, _ = w.Write([]byte(`{"id":"069a79f444e94726a5befca90e38aaf5","name":"Notch"}`))
		case "11111111222243338444555555555555":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()

	m := &MojangNames{BaseURL: srv.URL + "/", Client: srv.Client(), MaxPerCall: 2}
	notch := "069a79f4-44e9-4726-a5be-fca90e38aaf5"
	unknown := "11111111-2222-4333-8444-555555555555"
	offline := "11111111-2222-3333-8444-555555555555"
	limited := "99999999-2222-4333-8444-555555555555"

	got := m.Lookup(context.Background(), []string{strings.ToUpper(notch), unknown, offline})
	if got[notch] != "Notch" || len(got) != 1 {
		t.Errorf("got %v", got)
	}
	if calls.Load() != 2 {
		t.Errorf("offline-mode UUIDs must not be looked up: %d calls", calls.Load())
	}
	// hits and misses are cached
	_ = m.Lookup(context.Background(), []string{notch, unknown})
	if calls.Load() != 2 {
		t.Errorf("cache not used: %d calls", calls.Load())
	}
	// rate limited answers are not cached
	_ = m.Lookup(context.Background(), []string{limited})
	_ = m.Lookup(context.Background(), []string{limited})
	if calls.Load() != 4 {
		t.Errorf("errors must not be cached: %d calls", calls.Load())
	}
	// at most MaxPerCall requests
	m.Reset()
	before := calls.Load()
	_ = m.Lookup(context.Background(), []string{notch, unknown, limited})
	if calls.Load()-before != 2 {
		t.Errorf("cap: %d calls", calls.Load()-before)
	}
}
