package runner

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/saintparish4/tokbench/internal/client"
)

// fake is a Streamer whose requests take exactly latency. Inside a synctest
// bubble that latency passes on a fake clock, so tests are instant and exact.
type fake struct {
	latency time.Duration
	fail    func(call int64) bool

	calls   atomic.Int64
	mu      sync.Mutex
	prompts []string
}

func (f *fake) Stream(ctx context.Context, prompt string) (client.Trace, error) {
	call := f.calls.Add(1)
	f.mu.Lock()
	f.prompts = append(f.prompts, prompt)
	f.mu.Unlock()

	start := time.Now()
	select {
	case <-ctx.Done():
		return client.Trace{}, ctx.Err()
	case <-time.After(f.latency):
	}
	if f.fail != nil && f.fail(call) {
		return client.Trace{}, errors.New("boom")
	}
	end := time.Now()
	return client.Trace{
		Start:  start,
		Chunks: []time.Time{end},
		End:    end,
		Usage:  &client.Usage{PromptTokens: 5, CompletionTokens: 10},
	}, nil
}

func config(levels ...int) Config {
	return Config{Levels: levels, Timeout: time.Minute, Prompts: []string{"a", "b"}}
}

func TestRunStopsAtTheRequestCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(1, 4)
		cfg.Requests = 8
		levels, err := Run(t.Context(), &fake{latency: time.Second}, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(levels) != 2 {
			t.Fatalf("got %d levels, want 2", len(levels))
		}
		// 8 one-second requests: 8s one at a time, 2s four at a time.
		for i, wantWall := range []time.Duration{8 * time.Second, 2 * time.Second} {
			if n := len(levels[i].Samples); n != 8 {
				t.Errorf("level %d: %d samples, want 8", i, n)
			}
			if levels[i].Wall != wantWall {
				t.Errorf("level %d: wall %v, want %v", i, levels[i].Wall, wantWall)
			}
		}
	})
}

func TestRunStopsStartingRequestsAtTheDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config(2)
		cfg.Duration = 10 * time.Second
		levels, err := Run(t.Context(), &fake{latency: 3 * time.Second}, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		// Each worker starts at 0s, 3s, 6s and 9s. The 9s request is in
		// flight at the 10s deadline, so it finishes at 12s and counts.
		if n := len(levels[0].Samples); n != 8 {
			t.Errorf("%d samples, want 8", n)
		}
		if levels[0].Wall != 12*time.Second {
			t.Errorf("wall %v, want 12s", levels[0].Wall)
		}
	})
}

func TestRunDoesNotMeasureWarmup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{latency: time.Second}
		cfg := config(3)
		cfg.Requests = 6
		cfg.Warmup = 2
		levels, err := Run(t.Context(), f, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(levels[0].Samples); n != 6 {
			t.Errorf("%d samples, want 6", n)
		}
		if calls := f.calls.Load(); calls != 12 {
			t.Errorf("%d requests sent, want 12 (3 workers x 2 warmup, then 6 measured)", calls)
		}
		if levels[0].Wall != 2*time.Second {
			t.Errorf("wall %v, want 2s with warmup time excluded", levels[0].Wall)
		}
	})
}

func TestRunFailsFastWhenWarmupFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{latency: time.Second, fail: func(int64) bool { return true }}
		cfg := config(4)
		cfg.Requests = 100
		cfg.Warmup = 1
		levels, err := Run(t.Context(), f, cfg, nil)
		if err == nil || !strings.Contains(err.Error(), "warmup at concurrency 4") {
			t.Fatalf("err = %v, want a warmup failure", err)
		}
		if len(levels) != 0 {
			t.Errorf("got %d levels, want none", len(levels))
		}
		if calls := f.calls.Load(); calls != 4 {
			t.Errorf("%d requests sent, want only the 4 warmup requests", calls)
		}
	})
}

func TestRunCountsFailuresSeparately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{latency: time.Second, fail: func(call int64) bool { return call%2 == 0 }}
		cfg := config(1)
		cfg.Requests = 10
		levels, err := Run(t.Context(), f, cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ok, failed := len(levels[0].Samples), len(levels[0].Errors); ok != 5 || failed != 5 {
			t.Errorf("%d ok and %d failed, want 5 and 5", ok, failed)
		}
	})
}

func TestRunReturnsFinishedLevelsWhenCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			// Level one ends at 2s; this lands in the middle of level two.
			time.Sleep(2500 * time.Millisecond)
			cancel()
		}()
		cfg := config(1, 1)
		cfg.Requests = 2
		levels, err := Run(ctx, &fake{latency: time.Second}, cfg, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(levels) != 1 || len(levels[0].Samples) != 2 {
			t.Errorf("got %d finished levels, want the first one intact", len(levels))
		}
	})
}

func TestRunCyclesPromptsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{latency: time.Second}
		cfg := config(1)
		cfg.Requests = 5
		var reported []int
		_, err := Run(t.Context(), f, cfg, func(lv Level) { reported = append(reported, lv.Concurrency) })
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"a", "b", "a", "b", "a"}; !slices.Equal(f.prompts, want) {
			t.Errorf("prompts sent = %v, want %v", f.prompts, want)
		}
		if !slices.Equal(reported, []int{1}) {
			t.Errorf("progress called for %v, want [1]", reported)
		}
	})
}
