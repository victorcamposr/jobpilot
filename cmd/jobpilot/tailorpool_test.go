package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTailorPool(t *testing.T) {
	ctx := context.Background()
	var running, peak atomic.Int32
	var mu sync.Mutex
	started := map[int]bool{}
	pool := startTailors(ctx, 8, 3, func(ctx context.Context, i int) (string, error) {
		mu.Lock()
		started[i] = true
		mu.Unlock()
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(time.Duration(8-i) * 5 * time.Millisecond) // later jobs finish first
		running.Add(-1)
		if i == 5 {
			return "", errors.New("lint failed")
		}
		return fmt.Sprint("job ", i), nil
	})
	defer pool.stop()
	for i := range 8 {
		if i == 0 {
			time.Sleep(100 * time.Millisecond)
			mu.Lock()
			n := len(started)
			mu.Unlock()
			if n > 3 {
				t.Fatalf("%d jobs started before the first was taken, want at most 3", n)
			}
		}
		d, err := pool.wait(ctx, i)
		if err != nil {
			t.Fatal(err)
		}
		if i == 5 {
			if d.err == nil {
				t.Errorf("job 5: no error")
			}
			continue
		}
		if d.line != fmt.Sprint("job ", i) || d.err != nil {
			t.Errorf("job %d: got %q %v", i, d.line, d.err)
		}
	}
	if p := peak.Load(); p > 3 || p < 2 {
		t.Errorf("peak parallel tailoring = %d, want 2-3", p)
	}
}

func TestTailorPoolStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pool := startTailors(ctx, 5, 2, func(ctx context.Context, i int) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	cancel()
	if _, err := pool.wait(ctx, 0); err == nil {
		// The job may have answered first: its error is the cancel.
		t.Log("job 0 answered before the cancel was seen")
	}
	done := make(chan struct{})
	go func() { pool.stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not return")
	}
}
