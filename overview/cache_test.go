package overview

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCache_ReusesFreshValue(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &Cache[int]{TTL: 5 * time.Second, Now: func() time.Time { return now }}
	var calls atomic.Int32
	fetch := func(context.Context) (int, error) { return int(calls.Add(1)), nil }

	for i := 0; i < 3; i++ {
		v, err := c.Get(context.Background(), fetch)
		if err != nil || v != 1 {
			t.Fatalf("Get = %d, %v; want 1, nil", v, err)
		}
	}
	now = now.Add(4 * time.Second)
	if v, _ := c.Get(context.Background(), fetch); v != 1 {
		t.Fatalf("value refetched before the TTL ran out: %d", v)
	}
	now = now.Add(2 * time.Second)
	if v, _ := c.Get(context.Background(), fetch); v != 2 {
		t.Fatalf("value not refetched after the TTL: %d", v)
	}
}

func TestCache_ConcurrentCallersShareOneFetch(t *testing.T) {
	c := &Cache[int]{TTL: time.Minute}
	var calls atomic.Int32
	release := make(chan struct{})
	fetch := func(context.Context) (int, error) {
		calls.Add(1)
		<-release
		return 42, nil
	}

	var wg sync.WaitGroup
	results := make([]int, 10)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], _ = c.Get(context.Background(), fetch)
		}(i)
	}
	// let every caller reach the in-flight fetch
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("fetch ran %d times for concurrent callers, want 1", got)
	}
	for i, v := range results {
		if v != 42 {
			t.Fatalf("caller %d got %d, want 42", i, v)
		}
	}
}

func TestCache_ErrorsAreNotCached(t *testing.T) {
	c := &Cache[int]{TTL: time.Minute}
	fail := true
	fetch := func(context.Context) (int, error) {
		if fail {
			return 0, errors.New("boom")
		}
		return 7, nil
	}
	if _, err := c.Get(context.Background(), fetch); err == nil {
		t.Fatal("expected the fetch error")
	}
	fail = false
	if v, err := c.Get(context.Background(), fetch); err != nil || v != 7 {
		t.Fatalf("Get after an error = %d, %v; want 7, nil", v, err)
	}
}

func TestCache_CallerCancelDoesNotAbortSharedFetch(t *testing.T) {
	c := &Cache[int]{TTL: time.Minute}
	release := make(chan struct{})
	var fetchCtxErr atomic.Value
	fetch := func(ctx context.Context) (int, error) {
		<-release
		fetchCtxErr.Store(ctx.Err() == nil)
		return 5, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := c.Get(ctx, fetch)
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller got %v, want context.Canceled", err)
	}

	close(release)
	// a second caller gets the result of the fetch the first one started
	v, err := c.Get(context.Background(), fetch)
	if err != nil || v != 5 {
		t.Fatalf("Get = %d, %v; want 5, nil", v, err)
	}
	if ok, _ := fetchCtxErr.Load().(bool); !ok {
		t.Fatal("the shared fetch saw the caller's cancellation")
	}
}
