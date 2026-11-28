package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/saintparish4/tokbench/internal/metrics"
	"github.com/saintparish4/tokbench/internal/runner"
)

func sample(ttft time.Duration, source metrics.TokenSource) metrics.Sample {
	return metrics.Sample{
		TTFT:         ttft,
		Gaps:         []time.Duration{10 * time.Millisecond, 30 * time.Millisecond},
		Total:        time.Second,
		PromptTokens: 100,
		OutputTokens: 50,
		Chunks:       3,
		Source:       source,
		TokPerSec:    50,
	}
}

func level(samples ...metrics.Sample) runner.Level {
	return runner.Level{Concurrency: 2, Wall: 2 * time.Second, Samples: samples}
}

func TestBuildLevelAggregatesSamples(t *testing.T) {
	l := BuildLevel(level(
		sample(100*time.Millisecond, metrics.FromUsage),
		sample(300*time.Millisecond, metrics.FromUsage),
	), 3.60)

	if l.Concurrency != 2 || l.Requests != 2 || l.Errors != 0 || l.WallS != 2 {
		t.Errorf("counts: %+v", l)
	}
	if l.TTFTMs.N != 2 || l.TTFTMs.P50 != 100 || l.TTFTMs.P99 != 300 {
		t.Errorf("ttft: %+v", l.TTFTMs)
	}
	if l.ITLMs.N != 4 || l.ITLMs.Min != 10 || l.ITLMs.Max != 30 {
		t.Errorf("itl pools every gap from every request: %+v", l.ITLMs)
	}
	if l.OutputTokens != 100 || l.TextChunks != 6 || l.PromptTokensMean != 100 || l.OutputTokensMean != 50 {
		t.Errorf("tokens: %+v", l)
	}
	// 100 output tokens in 2s of wall time is 50 tok/s.
	if l.ThroughputTokPerSec != 50 {
		t.Errorf("throughput = %v, want 50", l.ThroughputTokPerSec)
	}
	// $3.60/h at 50 tok/s: 3.60 / (50 * 3600) * 1e6 = $20 per 1M.
	if l.USDPer1MOutput == nil || math.Abs(*l.USDPer1MOutput-20) > 1e-9 {
		t.Errorf("usd per 1M = %v, want 20", l.USDPer1MOutput)
	}
	if l.TokenSource != "usage" {
		t.Errorf("token source = %q, want usage", l.TokenSource)
	}
}

func TestBuildLevelLabelsTokenSource(t *testing.T) {
	usage := sample(time.Millisecond, metrics.FromUsage)
	chunks := sample(time.Millisecond, metrics.FromChunks)
	for want, lv := range map[string]runner.Level{
		"usage":  level(usage, usage),
		"chunks": level(chunks),
		"mixed":  level(usage, chunks),
		"none":   level(),
	} {
		if got := BuildLevel(lv, 0).TokenSource; got != want {
			t.Errorf("token source = %q, want %q", got, want)
		}
	}
}

func TestBuildLevelLeavesCostUnsetWithoutAPrice(t *testing.T) {
	if l := BuildLevel(level(sample(time.Millisecond, metrics.FromUsage)), 0); l.USDPer1MOutput != nil {
		t.Errorf("usd per 1M = %v, want nil when no hourly price is given", *l.USDPer1MOutput)
	}
	if l := BuildLevel(level(), 3.60); l.USDPer1MOutput != nil {
		t.Errorf("usd per 1M = %v, want nil when nothing was generated", *l.USDPer1MOutput)
	}
}

func TestBuildLevelGroupsErrorsByMessage(t *testing.T) {
	lv := level()
	lv.Errors = []error{errors.New("status 429: slow down"), errors.New("status 429: slow down"), errors.New("boom")}
	l := BuildLevel(lv, 0)
	if l.Errors != 3 || l.ErrorKinds["status 429: slow down"] != 2 || l.ErrorKinds["boom"] != 1 {
		t.Errorf("errors = %d, kinds = %v", l.Errors, l.ErrorKinds)
	}
}

func TestWriteTableShowsEveryLevelAndWarnsOnFallback(t *testing.T) {
	r := Report{
		Manifest: Manifest{Version: "dev", Model: "m", EndpointHost: "127.0.0.1:8080", Interrupted: true},
		Levels: []Level{
			BuildLevel(level(sample(time.Millisecond, metrics.FromUsage)), 3.60),
			BuildLevel(level(sample(time.Millisecond, metrics.FromChunks)), 0),
		},
	}
	var b bytes.Buffer
	if err := WriteTable(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"model=m", "host=127.0.0.1:8080", "label=-",
		// One 50-token sample in 2s is 25 tok/s: 3.60 / (25 * 3600) * 1e6 = $40.
		"ttft p99", "$/1M out", "40.000", "n/a",
		"counted tokens from chunks", "the run was interrupted",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table is missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "WARNING"); n != 2 {
		t.Errorf("%d warnings, want 2 (one fallback level, one interruption)", n)
	}
}

func TestWriteJSONRoundTrips(t *testing.T) {
	in := Report{
		Manifest: Manifest{
			Tool: "tokbench", Version: "0.1.0", Model: "m", Concurrency: []int{1, 2},
			StartedAt: time.Date(2026, 12, 13, 18, 0, 0, 0, time.UTC), PromptSetSHA256: "abc",
		},
		Levels: []Level{BuildLevel(level(sample(100*time.Millisecond, metrics.FromUsage)), 3.60)},
	}
	var b bytes.Buffer
	if err := WriteJSON(&b, in); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"manifest"`, `"endpoint_host"`, `"ttft_ms"`, `"usd_per_1m_output_tokens"`, `"token_source"`} {
		if !strings.Contains(b.String(), key) {
			t.Errorf("JSON is missing key %s", key)
		}
	}
	var out Report
	if err := json.Unmarshal(b.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Manifest.Model != "m" || !out.Manifest.StartedAt.Equal(in.Manifest.StartedAt) || len(out.Levels) != 1 {
		t.Fatalf("round trip lost data: %+v", out)
	}
	if out.Levels[0].TTFTMs != in.Levels[0].TTFTMs || *out.Levels[0].USDPer1MOutput != *in.Levels[0].USDPer1MOutput {
		t.Errorf("level changed in round trip: %+v", out.Levels[0])
	}
}
