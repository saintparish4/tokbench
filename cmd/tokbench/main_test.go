package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saintparish4/tokbench/internal/report"
	"github.com/saintparish4/tokbench/internal/stub"
)

func runCLI(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = run(t.Context(), args, func(string) string { return "" }, &out, &errOut)
	return out.String(), errOut.String(), err
}

// sweep is a two-level run small enough to finish instantly against the stub.
func sweep(baseURL string, extra ...string) []string {
	args := []string{
		"run", "--base-url", baseURL + "/v1", "--model", "stub",
		"--concurrency", "1,2", "--requests", "4", "--duration", "0",
		"--gen-tokens", "8", "--prompt-tokens", "16",
	}
	return append(args, extra...)
}

func TestRunSweepReportsEveryLevel(t *testing.T) {
	srv := httptest.NewServer(stub.Handler(stub.Options{}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "run.json")

	out, progress, err := runCLI(t, sweep(srv.URL,
		"--gpu-hourly-usd", "3.60", "--gpu-type", "none", "--label", "stub",
		"--ignore-eos", "--format", "json", "--out", path)...)
	if err != nil {
		t.Fatal(err)
	}
	var rep report.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("stdout is not a report: %v\n%s", err, out)
	}
	if len(rep.Levels) != 2 {
		t.Fatalf("got %d levels, want 2", len(rep.Levels))
	}
	for _, l := range rep.Levels {
		if l.Requests != 4 || l.Errors != 0 || l.OutputTokens != 32 || l.TokenSource != "usage" {
			t.Errorf("concurrency %d: %+v", l.Concurrency, l)
		}
		if l.USDPer1MOutput == nil {
			t.Errorf("concurrency %d: no cost despite a price and throughput", l.Concurrency)
		}
	}
	m := rep.Manifest
	if m.EndpointHost != strings.TrimPrefix(srv.URL, "http://") || m.Label != "stub" || m.GPUType != "none" {
		t.Errorf("manifest identity: %+v", m)
	}
	if len(m.PromptSetSHA256) != 64 || m.GenTokens != 8 || !m.IgnoreEOS || m.Interrupted {
		t.Errorf("manifest run settings: %+v", m)
	}
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(file) != out {
		t.Error("--out file differs from the JSON on stdout")
	}
	if n := strings.Count(progress, "concurrency "); n != 2 {
		t.Errorf("%d progress lines on stderr, want 2", n)
	}
}

func TestRunTableWarnsOnChunkCountFallback(t *testing.T) {
	srv := httptest.NewServer(stub.Handler(stub.Options{OmitUsage: true}))
	defer srv.Close()

	out, _, err := runCLI(t, sweep(srv.URL)...)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ttft p99") || strings.Count(out, "counted tokens from chunks") != 2 {
		t.Errorf("want a table with one fallback warning per level:\n%s", out)
	}
}

func TestRunNeverPrintsTheAPIKey(t *testing.T) {
	srv := httptest.NewServer(stub.Handler(stub.Options{}))
	defer srv.Close()

	out, progress, err := runCLI(t, sweep(srv.URL, "--api-key", "sk-do-not-print", "--format", "json")...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+progress, "sk-do-not-print") {
		t.Error("the API key appears in the output")
	}
}

func TestRunFailsFastWhenEndpointIsDown(t *testing.T) {
	srv := httptest.NewServer(stub.Handler(stub.Options{}))
	srv.Close()

	out, _, err := runCLI(t, sweep(srv.URL)...)
	if err == nil || !strings.Contains(err.Error(), "warmup at concurrency 1") {
		t.Fatalf("err = %v, want a warmup failure", err)
	}
	if out != "" {
		t.Errorf("a report was printed for a run that measured nothing:\n%s", out)
	}
}

func TestVersionPrintsVersion(t *testing.T) {
	out, _, err := runCLI(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if out != "dev\n" {
		t.Errorf("version output = %q, want %q", out, "dev\n")
	}
}

func TestRunRejectsMissingAndUnknownCommands(t *testing.T) {
	if _, _, err := runCLI(t); err == nil {
		t.Error("no arguments: run returned no error")
	}
	if _, _, err := runCLI(t, "frobnicate"); err == nil {
		t.Error("unknown command: run returned no error")
	}
}

func TestCompareAcceptsMatchedPairAndRejectsUnmatched(t *testing.T) {
	srv := httptest.NewServer(stub.Handler(stub.Options{}))
	defer srv.Close()
	dir := t.TempDir()
	write := func(name string, extra ...string) string {
		path := filepath.Join(dir, name+".json")
		args := sweep(srv.URL, append([]string{"--label", name, "--out", path}, extra...)...)
		if _, _, err := runCLI(t, args...); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a, b, short := write("cloud-a"), write("cloud-b"), write("cloud-c", "--gen-tokens", "4")
	eos := write("cloud-d", "--ignore-eos")

	out, _, err := runCLI(t, "compare", a, b)
	if err != nil {
		t.Fatalf("matched pair rejected: %v\n%s", err, out)
	}
	if !strings.Contains(out, "| 1 | cloud-a |") || !strings.Contains(out, "Fairness check passed") {
		t.Errorf("unexpected output for a matched pair:\n%s", out)
	}

	out, _, err = runCLI(t, "compare", a, short)
	if err == nil {
		t.Fatal("pair with different --gen-tokens was accepted")
	}
	if !strings.Contains(out, "gen tokens: 8 vs 4") {
		t.Errorf("mismatch is not explained:\n%s", out)
	}

	out, _, err = runCLI(t, "compare", a, eos)
	if err == nil {
		t.Fatal("pair with and without --ignore-eos was accepted")
	}
	if !strings.Contains(out, "ignore_eos: false vs true") {
		t.Errorf("ignore_eos mismatch is not explained:\n%s", out)
	}
}
