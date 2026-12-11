package compare

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saintparish4/tokbench/internal/report"
)

func fixture(label string, hourly float64) report.Report {
	usd := 0.5
	level := func(conc int) report.Level {
		return report.Level{
			Concurrency: conc, Requests: 10 * conc,
			OutputTokensMean: 256, TokenSource: "usage", USDPer1MOutput: &usd,
		}
	}
	return report.Report{
		Manifest: report.Manifest{
			Label: label, Version: "0.1.0-rc.1", Commit: "abc123", Model: "m", GPUType: "H100",
			GPUHourlyUSD: hourly, Concurrency: []int{1, 2}, DurationPerLevelS: 180, WarmupPerWorker: 1,
			PromptTokensTarget: 512, GenTokens: 256, Prompts: 16, Seed: 1, PromptSetSHA256: "feed",
		},
		Levels: []report.Level{level(1), level(2)},
	}
}

func TestMismatchesIsEmptyForLikeForLikeRuns(t *testing.T) {
	got := Mismatches(fixture("lambda-h100", 4.59), fixture("runpod-h100", 4.39))
	if len(got) != 0 {
		t.Errorf("label and price may differ, but got: %v", got)
	}
}

func TestMismatchesFlagsEachUnfairDifference(t *testing.T) {
	cases := map[string]func(r *report.Report){
		"binary version":    func(r *report.Report) { r.Manifest.Version = "0.1.0" },
		"binary commit":     func(r *report.Report) { r.Manifest.Commit = "def456" },
		"model":             func(r *report.Report) { r.Manifest.Model = "other" },
		"gpu type":          func(r *report.Report) { r.Manifest.GPUType = "B200" },
		"concurrency sweep": func(r *report.Report) { r.Manifest.Concurrency = []int{1, 4} },
		"duration per":      func(r *report.Report) { r.Manifest.DurationPerLevelS = 60 },
		"gen tokens":        func(r *report.Report) { r.Manifest.GenTokens = 128 },
		"ignore_eos":        func(r *report.Report) { r.Manifest.IgnoreEOS = true },
		"seed":              func(r *report.Report) { r.Manifest.Seed = 2 },
		"prompt set sha256": func(r *report.Report) { r.Manifest.PromptSetSHA256 = "beef" },
		"distinct --label":  func(r *report.Report) { r.Manifest.Label = "lambda-h100" },
		"interrupted":       func(r *report.Report) { r.Manifest.Interrupted = true },
		"counted from":      func(r *report.Report) { r.Levels[1].TokenSource = "chunks" },
		"mean output":       func(r *report.Report) { r.Levels[0].OutputTokensMean = 200 },
	}
	for want, mutate := range cases {
		a, b := fixture("lambda-h100", 4.59), fixture("runpod-h100", 4.39)
		mutate(&b)
		got := Mismatches(a, b)
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("%s: got %v, want exactly one mismatch mentioning it", want, got)
		}
	}
}

func TestMismatchesToleratesSmallOutputLengthDrift(t *testing.T) {
	a, b := fixture("lambda-h100", 4.59), fixture("runpod-h100", 4.39)
	b.Levels[0].OutputTokensMean = 250
	if got := Mismatches(a, b); len(got) != 0 {
		t.Errorf("250 vs 256 tokens is within 5%%, but got: %v", got)
	}
}

func TestMarkdownPairsRunsAtEachLevel(t *testing.T) {
	out := Markdown(fixture("lambda-h100", 4.59), fixture("runpod-h100", 4.39))
	for _, want := range []string{
		"| conc | run |",
		"| 1 | lambda-h100 | 10 | 0 |",
		"| 1 | runpod-h100 | 10 | 0 |",
		"| 2 | runpod-h100 | 20 | 0 |",
		"| 0.500 |",
		"- lambda-h100: H100 at $4.59/h, model m, tokbench 0.1.0-rc.1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown is missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "\n| "); n != 4 {
		t.Errorf("%d data rows, want 4 (two runs at two levels)", n)
	}
}

func TestLoadReadsAWrittenReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.json")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := report.WriteJSON(f, fixture("lambda-h100", 4.59)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if Name(r) != "lambda-h100" || len(r.Levels) != 2 || *r.Levels[0].USDPer1MOutput != 0.5 {
		t.Errorf("loaded report: %+v", r)
	}
}

func TestLoadRejectsMissingMalformedAndEmptyReports(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"bad.json": "not json", "empty.json": "{}"}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"missing.json", "bad.json", "empty.json"} {
		if _, err := Load(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s: Load returned no error", name)
		}
	}
}
