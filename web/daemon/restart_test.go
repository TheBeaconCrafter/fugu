package daemon

import (
	"errors"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
)

func TestStartWhenStopped(t *testing.T) {
	poll := time.Millisecond

	t.Run("retries while post-execution still holds the run lock", func(t *testing.T) {
		starts := 0
		err := startWhenStopped(func() error { return nil }, func() error {
			starts++
			if starts < 3 {
				return pufferpanel.ErrServerRunning
			}
			return nil
		}, time.Second, poll)
		if err != nil || starts != 3 {
			t.Fatalf("err %v after %d starts, want nil after 3", err, starts)
		}
	})

	t.Run("waits for the process to stop before starting", func(t *testing.T) {
		checks, starts := 0, 0
		err := startWhenStopped(func() error {
			checks++
			if checks < 3 {
				return pufferpanel.ErrServerRunning
			}
			return nil
		}, func() error { starts++; return nil }, time.Second, poll)
		if err != nil || starts != 1 || checks != 3 {
			t.Fatalf("err %v, %d starts, %d checks", err, starts, checks)
		}
	})

	t.Run("returns other start errors at once", func(t *testing.T) {
		boom := errors.New("boom")
		starts := 0
		err := startWhenStopped(func() error { return nil }, func() error { starts++; return boom }, time.Second, poll)
		if !errors.Is(err, boom) || starts != 1 {
			t.Fatalf("err %v after %d starts", err, starts)
		}
	})

	t.Run("gives up after the timeout", func(t *testing.T) {
		starts := 0
		err := startWhenStopped(func() error { return nil }, func() error { starts++; return pufferpanel.ErrServerRunning }, 20*time.Millisecond, poll)
		if !errors.Is(err, pufferpanel.ErrServerRunning) || starts == 0 {
			t.Fatalf("err %v after %d starts", err, starts)
		}
		err = startWhenStopped(func() error { return pufferpanel.ErrServerRunning }, func() error { t.Fatal("started a running server"); return nil }, 20*time.Millisecond, poll)
		if !errors.Is(err, pufferpanel.ErrServerRunning) {
			t.Fatalf("err %v", err)
		}
	})
}
