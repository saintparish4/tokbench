// Package runner drives the concurrency sweep: for each level it keeps
// exactly that many requests in flight and collects one Sample per request.
//
// The load model is a closed loop. A level with concurrency N starts N
// workers; each sends a request, waits for the whole stream, then sends the
// next. A level ends when Requests have been started or Duration has passed.
// After the deadline no new request starts, but requests already in flight
// run to completion and are counted, because dropping them would discard
// exactly the slow requests a tail percentile exists to show. Level.Wall
// therefore runs slightly past Duration, and for its last few seconds fewer
// than N streams are active.
//
// Before each level every worker sends Warmup unmeasured requests. That opens
// the connections the level will reuse, and it is the fail-fast check: a
// warmup error aborts the run instead of producing a level of failures.
//
// Failures during a level are recorded, never retried, and followed by a
// short pause so a dead endpoint cannot be hammered in a tight loop.
package runner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/saintparish4/tokbench/internal/client"
	"github.com/saintparish4/tokbench/internal/metrics"
)

// errorBackoff is how long a worker waits after a failed request.
const errorBackoff = 250 * time.Millisecond

// Streamer is the one thing the runner needs from a client.
type Streamer interface {
	Stream(ctx context.Context, prompt string) (client.Trace, error)
}

// Config describes a sweep.
type Config struct {
	Levels   []int         // concurrency levels, run in order
	Requests int           // measured requests per level; 0 means no cap
	Duration time.Duration // time per level; 0 means no limit
	Warmup   int           // unmeasured requests per worker before each level
	Timeout  time.Duration // per request
	Prompts  []string      // request i sends Prompts[i % len(Prompts)]
}

// Level is everything measured at one concurrency.
type Level struct {
	Concurrency int
	Wall        time.Duration // first measured request sent to last one finished
	Samples     []metrics.Sample
	Errors      []error
}

// Run executes every level in order, calling progress (if not nil) after
// each. On error it returns the levels that completed before it.
func Run(ctx context.Context, s Streamer, cfg Config, progress func(Level)) ([]Level, error) {
	if len(cfg.Prompts) == 0 {
		return nil, errors.New("runner: no prompts")
	}
	var done []Level
	for _, n := range cfg.Levels {
		lv, err := runLevel(ctx, s, cfg, n)
		if err != nil {
			return done, err
		}
		done = append(done, lv)
		if progress != nil {
			progress(lv)
		}
	}
	return done, nil
}

func runLevel(ctx context.Context, s Streamer, cfg Config, n int) (Level, error) {
	var (
		wg       sync.WaitGroup
		warmOnce sync.Once
		warmErr  error
	)
	for w := range n {
		wg.Go(func() {
			for i := range cfg.Warmup {
				if _, err := one(ctx, s, cfg, w+i); err != nil {
					warmOnce.Do(func() { warmErr = err })
					return
				}
			}
		})
	}
	wg.Wait()
	if warmErr != nil {
		return Level{}, fmt.Errorf("warmup at concurrency %d: %w", n, warmErr)
	}

	var (
		mu   sync.Mutex
		next atomic.Int64
	)
	lv := Level{Concurrency: n}
	start := time.Now()
	deadline := start.Add(cfg.Duration)
	for range n {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if cfg.Requests > 0 && i >= cfg.Requests {
					return
				}
				if cfg.Duration > 0 && !time.Now().Before(deadline) {
					return
				}
				if ctx.Err() != nil {
					return
				}
				sample, err := one(ctx, s, cfg, i)
				mu.Lock()
				if err != nil {
					lv.Errors = append(lv.Errors, err)
				} else {
					lv.Samples = append(lv.Samples, sample)
				}
				mu.Unlock()
				if err != nil {
					select {
					case <-ctx.Done():
					case <-time.After(errorBackoff):
					}
				}
			}
		})
	}
	wg.Wait()
	lv.Wall = time.Since(start)
	if err := ctx.Err(); err != nil {
		return Level{}, err
	}
	return lv, nil
}

// one sends request number i and reduces it to a Sample.
func one(ctx context.Context, s Streamer, cfg Config, i int) (metrics.Sample, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	tr, err := s.Stream(ctx, cfg.Prompts[i%len(cfg.Prompts)])
	if err != nil {
		return metrics.Sample{}, err
	}
	return metrics.FromTrace(tr)
}
