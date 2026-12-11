// Package compare puts two tokbench reports side by side and decides whether
// they are a fair pair.
//
// A comparison is only worth publishing if the two runs differ in the thing
// being compared (the cloud) and in nothing else. Mismatches is that rule as
// code: it returns one line for every difference in what was run (binary,
// model, GPU type, sweep, prompt set, ignore_eos), in how tokens were counted, or in how
// much text came back. An empty result is the only state in which a winner
// may be named. Hourly price and label are expected to differ and are never
// reported.
//
// Markdown renders the table for the README directly from the two reports,
// so a published number cannot be mistyped on its way out of a manifest.
package compare

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/saintparish4/tokbench/internal/report"
)

// maxLengthDrift is how far apart two runs' mean output lengths may be, as a
// fraction of the longer one, before the pair is called unfair
const maxLengthDrift = 0.05

// Load reads a report written by `tokbench run --out`
func Load(path string) (report.Report, error) {
	var r report.Report
	data, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	if len(r.Levels) == 0 {
		return r, fmt.Errorf("%s: report has no levels", path)
	}
	return r, nil
}

// Name is how a run is identified in output: its label, or its host if it
// was not given one
func Name(r report.Report) string {
	if r.Manifest.Label != "" {
		return r.Manifest.Label
	}
	return r.Manifest.EndpointHost
}

// Mismatches returns every reason a and b are not a like-for-like pair
func Mismatches(a, b report.Report) []string {
	var out []string
	ma, mb := a.Manifest, b.Manifest

	diff(&out, "binary version", ma.Version, mb.Version)
	diff(&out, "binary commit", ma.Commit, mb.Commit)
	diff(&out, "model", ma.Model, mb.Model)
	diff(&out, "gpu type", ma.GPUType, mb.GPUType)
	if !slices.Equal(ma.Concurrency, mb.Concurrency) {
		out = append(out, fmt.Sprintf("concurrency sweep: %v vs %v", ma.Concurrency, mb.Concurrency))
	}
	diff(&out, "requests per level", ma.RequestsPerLevel, mb.RequestsPerLevel)
	diff(&out, "duration per level (s)", ma.DurationPerLevelS, mb.DurationPerLevelS)
	diff(&out, "warmup per worker", ma.WarmupPerWorker, mb.WarmupPerWorker)
	diff(&out, "prompt tokens target", ma.PromptTokensTarget, mb.PromptTokensTarget)
	diff(&out, "gen tokens", ma.GenTokens, mb.GenTokens)
	diff(&out, "ignore_eos", ma.IgnoreEOS, mb.IgnoreEOS)
	diff(&out, "prompts in set", ma.Prompts, mb.Prompts)
	diff(&out, "seed", ma.Seed, mb.Seed)
	diff(&out, "prompt set sha256", ma.PromptSetSHA256, mb.PromptSetSHA256)

	if Name(a) == Name(b) {
		out = append(out, fmt.Sprintf("both runs are named %q; give each a distinct --label", Name(a)))
	}
	for _, r := range []report.Report{a, b} {
		if r.Manifest.Interrupted {
			out = append(out, fmt.Sprintf("%s: the run was interrupted", Name(r)))
		}
		for _, l := range r.Levels {
			if l.TokenSource != "usage" {
				out = append(out, fmt.Sprintf("%s concurrency %d: tokens counted from %s, not provider usage",
					Name(r), l.Concurrency, l.TokenSource))
			}
		}
	}
	for i := range min(len(a.Levels), len(b.Levels)) {
		x, y := a.Levels[i].OutputTokensMean, b.Levels[i].OutputTokensMean
		if math.Abs(x-y) > maxLengthDrift*math.Max(x, y) {
			out = append(out, fmt.Sprintf("concurrency %d: mean output tokens %.0f vs %.0f, more than 5%% apart",
				a.Levels[i].Concurrency, x, y))
		}
	}
	return out
}

func diff[T comparable](out *[]string, field string, x, y T) {
	if x != y {
		*out = append(*out, fmt.Sprintf("%s: %v vs %v", field, x, y))
	}
}

// Markdown renders both runs as one table, two rows per concurrency level,
// followed by a line of provenance for each run.
func Markdown(a, b report.Report) string {
	runs := []report.Report{a, b}
	var s strings.Builder
	s.WriteString("| conc | run | reqs | errs | TTFT p50 ms | TTFT p95 ms | TTFT p99 ms | ITL p50 ms | ITL p95 ms | ITL p99 ms | tok/s total | $/1M out |\n")
	s.WriteString("|---:|:---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for i := range max(len(a.Levels), len(b.Levels)) {
		for _, r := range runs {
			if i >= len(r.Levels) {
				continue
			}
			l := r.Levels[i]
			fmt.Fprintf(&s, "| %d | %s | %d | %d | %.1f | %.1f | %.1f | %.1f | %.1f | %.1f | %.1f | %s |\n",
				l.Concurrency, Name(r), l.Requests, l.Errors,
				l.TTFTMs.P50, l.TTFTMs.P95, l.TTFTMs.P99,
				l.ITLMs.P50, l.ITLMs.P95, l.ITLMs.P99,
				l.ThroughputTokPerSec, report.USD(l.USDPer1MOutput))
		}
	}
	s.WriteString("\n")
	for _, r := range runs {
		m := r.Manifest
		fmt.Fprintf(&s, "- %s: %s at $%.2f/h, model %s, tokbench %s, %s, estimated sweep spend $%.2f\n",
			Name(r), m.GPUType, m.GPUHourlyUSD, m.Model, m.Version,
			m.StartedAt.Format("2006-01-02"), m.EstGPUSpendUSD)
	}
	return s.String()
}
