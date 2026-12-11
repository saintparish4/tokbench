// Package report turns measured levels into the two things tokbench emits:
// a JSON document (manifest plus levels) and a human-readable table.
//
// The JSON is the record. directive/buildplan.md section 8 requires every
// number in the README to trace to a committed manifest, so the manifest
// names everything needed to judge or repeat a run: binary version and
// commit, endpoint host, model, GPU type and hourly price, the sweep, the
// prompt set's hash and seed, and the date. It never contains the API key;
// this package is not even given it.
//
// Units are in the field names: _ms, _s, _usd, tok_per_s. Two throughputs are
// reported and they answer different questions. request_tok_per_s is what one
// caller saw. throughput_tok_per_s is all output tokens over the level's wall
// time, and it is the one cost is derived from, because a GPU is billed while
// it serves every stream at once.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/saintparish4/tokbench/internal/cost"
	"github.com/saintparish4/tokbench/internal/metrics"
	"github.com/saintparish4/tokbench/internal/runner"
	"github.com/saintparish4/tokbench/internal/stats"
)

// Manifest records what produced a report.
type Manifest struct {
	Tool               string    `json:"tool"`
	Version            string    `json:"version"`
	Commit             string    `json:"commit"`
	StartedAt          time.Time `json:"started_at"`
	Label              string    `json:"label"`
	EndpointHost       string    `json:"endpoint_host"`
	Model              string    `json:"model"`
	GPUType            string    `json:"gpu_type"`
	GPUHourlyUSD       float64   `json:"gpu_hourly_usd"`
	Concurrency        []int     `json:"concurrency"`
	RequestsPerLevel   int       `json:"requests_per_level"`
	DurationPerLevelS  float64   `json:"duration_per_level_s"`
	WarmupPerWorker    int       `json:"warmup_per_worker"`
	TimeoutS           float64   `json:"timeout_s"`
	PromptTokensTarget int       `json:"prompt_tokens_target"`
	GenTokens          int       `json:"gen_tokens"`
	IgnoreEOS          bool      `json:"ignore_eos"`
	Prompts            int       `json:"prompts"`
	Seed               int64     `json:"seed"`
	PromptSetSHA256    string    `json:"prompt_set_sha256"`
	WallS              float64   `json:"wall_s"`
	EstGPUSpendUSD     float64   `json:"est_gpu_spend_usd"`
	Interrupted        bool      `json:"interrupted"`
}

// Level is the summary of one concurrency level.
type Level struct {
	Concurrency         int            `json:"concurrency"`
	Requests            int            `json:"requests"`
	Errors              int            `json:"errors"`
	ErrorKinds          map[string]int `json:"error_kinds,omitempty"`
	WallS               float64        `json:"wall_s"`
	TTFTMs              stats.Summary  `json:"ttft_ms"`
	ITLMs               stats.Summary  `json:"itl_ms"`
	RequestTokPerSec    stats.Summary  `json:"request_tok_per_s"`
	ThroughputTokPerSec float64        `json:"throughput_tok_per_s"`
	USDPer1MOutput      *float64       `json:"usd_per_1m_output_tokens"`
	OutputTokens        int            `json:"output_tokens"`
	TextChunks          int            `json:"text_chunks"`
	PromptTokensMean    float64        `json:"prompt_tokens_mean"`
	OutputTokensMean    float64        `json:"output_tokens_mean"`
	TokenSource         string         `json:"token_source"`
}

// Report is the whole JSON document.
type Report struct {
	Manifest Manifest `json:"manifest"`
	Levels   []Level  `json:"levels"`
}

// BuildLevel summarizes one runner level. hourlyUSD of 0 leaves cost unset.
func BuildLevel(lv runner.Level, hourlyUSD float64) Level {
	out := Level{
		Concurrency: lv.Concurrency,
		Requests:    len(lv.Samples),
		Errors:      len(lv.Errors),
		WallS:       lv.Wall.Seconds(),
	}
	var (
		ttft, itl, rate []float64
		promptTokens    int
		sawUsage        bool
		sawChunks       bool
	)
	for _, s := range lv.Samples {
		ttft = append(ttft, ms(s.TTFT))
		for _, g := range s.Gaps {
			itl = append(itl, ms(g))
		}
		rate = append(rate, s.TokPerSec)
		out.OutputTokens += s.OutputTokens
		out.TextChunks += s.Chunks
		promptTokens += s.PromptTokens
		if s.Source == metrics.FromUsage {
			sawUsage = true
		} else {
			sawChunks = true
		}
	}
	out.TTFTMs = stats.Summarize(ttft)
	out.ITLMs = stats.Summarize(itl)
	out.RequestTokPerSec = stats.Summarize(rate)
	if n := len(lv.Samples); n > 0 {
		out.PromptTokensMean = float64(promptTokens) / float64(n)
		out.OutputTokensMean = float64(out.OutputTokens) / float64(n)
	}
	if out.WallS > 0 {
		out.ThroughputTokPerSec = float64(out.OutputTokens) / out.WallS
	}
	if usd, ok := cost.PerMillion(hourlyUSD, out.ThroughputTokPerSec); ok {
		out.USDPer1MOutput = &usd
	}
	switch {
	case sawUsage && sawChunks:
		out.TokenSource = "mixed"
	case sawUsage:
		out.TokenSource = string(metrics.FromUsage)
	case sawChunks:
		out.TokenSource = string(metrics.FromChunks)
	default:
		out.TokenSource = "none"
	}
	for _, err := range lv.Errors {
		if out.ErrorKinds == nil {
			out.ErrorKinds = map[string]int{}
		}
		out.ErrorKinds[clip(err.Error())]++
	}
	return out
}

// WriteJSON writes the report as indented JSON.
func WriteJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// WriteTable writes a one-line manifest summary, one row per level, and a
// warning for anything a reader must not miss.
func WriteTable(w io.Writer, r Report) error {
	m := r.Manifest
	var b strings.Builder
	fmt.Fprintf(&b, "tokbench %s  label=%s  model=%s  host=%s  gpu=%s  usd/h=%.2f\n",
		m.Version, dash(m.Label), m.Model, m.EndpointHost, dash(m.GPUType), m.GPUHourlyUSD)
	b.WriteString("latency in ms; tok/s total = output tokens / level wall time; $/1M out is derived from tok/s total\n\n")

	var rows strings.Builder
	rows.WriteString("conc\treqs\terrs\tttft p50\tttft p95\tttft p99\titl p50\titl p95\titl p99\treq tok/s p50\ttok/s total\t$/1M out\t\n")
	for _, l := range r.Levels {
		fmt.Fprintf(&rows, "%d\t%d\t%d\t%.1f\t%.1f\t%.1f\t%.1f\t%.1f\t%.1f\t%.1f\t%.1f\t%s\t\n",
			l.Concurrency, l.Requests, l.Errors,
			l.TTFTMs.P50, l.TTFTMs.P95, l.TTFTMs.P99,
			l.ITLMs.P50, l.ITLMs.P95, l.ITLMs.P99,
			l.RequestTokPerSec.P50, l.ThroughputTokPerSec, USD(l.USDPer1MOutput))
	}
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', tabwriter.AlignRight)
	if _, err := io.WriteString(tw, rows.String()); err != nil {
		return err
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	for _, l := range r.Levels {
		if l.Requests > 0 && l.TokenSource != string(metrics.FromUsage) {
			fmt.Fprintf(&b, "WARNING: concurrency %d counted tokens from %s, not provider usage; its tok/s and $/1M are chunk-based\n",
				l.Concurrency, l.TokenSource)
		}
	}
	if m.Interrupted {
		b.WriteString("WARNING: the run was interrupted; later levels are missing\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// USD formats an optional dollar amount for a table cell.
func USD(v *float64) string {
	if v == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.3f", *v)
}

func ms(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// clip bounds an error message so one noisy failure cannot bloat the report.
func clip(s string) string {
	if len(s) > 120 {
		return s[:120]
	}
	return s
}
