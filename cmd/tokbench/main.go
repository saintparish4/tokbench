// Command tokbench benchmarks an OpenAI-compatible chat-completions endpoint.
//
// `tokbench run` sends the same seeded prompt set at each concurrency level,
// measures time to first token, inter-token latency and tokens per second
// from the event stream, and reports p50/p95/p99 per level with an estimated
// cost per million output tokens. The result is a table or JSON on stdout,
// and optionally a JSON file whose manifest records what produced it.
//
// All logic lives in run, which takes its arguments, environment and writers
// as parameters so the tests can drive the whole CLI in-process. Progress is
// written to stderr so stdout stays machine-readable.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/saintparish4/tokbench/internal/client"
	"github.com/saintparish4/tokbench/internal/compare"
	"github.com/saintparish4/tokbench/internal/config"
	"github.com/saintparish4/tokbench/internal/cost"
	"github.com/saintparish4/tokbench/internal/prompt"
	"github.com/saintparish4/tokbench/internal/report"
	"github.com/saintparish4/tokbench/internal/runner"
)

// version is overwritten at release time with -ldflags "-X main.version=...".
var version = "dev"

const usage = "usage: tokbench <run|compare|version> [flags]; see tokbench run -h"

func main() {
	os.Exit(realMain())
}

func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintln(os.Stderr, "tokbench:", err)
	return 1
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case "run":
		return bench(ctx, args[1:], getenv, stdout, stderr)
	case "compare":
		return compareRuns(args[1:], stdout)
	default:
		return fmt.Errorf("unknown command %q; %s", args[0], usage)
	}
}

func bench(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, err := config.Parse(args, getenv, stderr)
	if err != nil {
		return err
	}
	prompts, err := prompt.Set(uint64(cfg.Seed), cfg.Prompts, cfg.PromptTokens)
	if err != nil {
		return err
	}
	c := &client.Client{
		BaseURL:   cfg.BaseURL,
		APIKey:    cfg.APIKey,
		Model:     cfg.Model,
		MaxTokens: cfg.GenTokens,
		Seed:      cfg.Seed,
		IgnoreEOS: cfg.IgnoreEOS,
		HTTP:      client.NewHTTPClient(slices.Max(cfg.Concurrency)),
		Now:       time.Now,
	}

	started := time.Now()
	levels, runErr := runner.Run(ctx, c, runner.Config{
		Levels:   cfg.Concurrency,
		Requests: cfg.Requests,
		Duration: cfg.Duration,
		Warmup:   cfg.Warmup,
		Timeout:  cfg.Timeout,
		Prompts:  prompts,
	}, func(lv runner.Level) {
		_, _ = fmt.Fprintf(stderr, "concurrency %d: %d ok, %d failed, %s\n",
			lv.Concurrency, len(lv.Samples), len(lv.Errors), lv.Wall.Round(time.Millisecond))
	})
	if len(levels) == 0 {
		return runErr
	}
	wall := time.Since(started)

	rep := report.Report{Manifest: report.Manifest{
		Tool:               "tokbench",
		Version:            version,
		Commit:             commit(),
		StartedAt:          started.UTC().Truncate(time.Second),
		Label:              cfg.Label,
		EndpointHost:       cfg.Host(),
		Model:              cfg.Model,
		GPUType:            cfg.GPUType,
		GPUHourlyUSD:       cfg.GPUHourlyUSD,
		Concurrency:        cfg.Concurrency,
		RequestsPerLevel:   cfg.Requests,
		DurationPerLevelS:  cfg.Duration.Seconds(),
		WarmupPerWorker:    cfg.Warmup,
		TimeoutS:           cfg.Timeout.Seconds(),
		PromptTokensTarget: cfg.PromptTokens,
		GenTokens:          cfg.GenTokens,
		IgnoreEOS:          cfg.IgnoreEOS,
		Prompts:            cfg.Prompts,
		Seed:               cfg.Seed,
		PromptSetSHA256:    prompt.Hash(prompts),
		WallS:              wall.Seconds(),
		EstGPUSpendUSD:     cost.Spend(cfg.GPUHourlyUSD, wall),
		Interrupted:        runErr != nil,
	}}
	for _, lv := range levels {
		rep.Levels = append(rep.Levels, report.BuildLevel(lv, cfg.GPUHourlyUSD))
	}
	if err := emit(rep, cfg, stdout); err != nil {
		return err
	}
	if runErr != nil {
		return fmt.Errorf("stopped after %d of %d levels: %w", len(levels), len(cfg.Concurrency), runErr)
	}
	return nil
}

func compareRuns(args []string, stdout io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: tokbench compare A.json B.json")
	}
	a, err := compare.Load(args[0])
	if err != nil {
		return err
	}
	b, err := compare.Load(args[1])
	if err != nil {
		return err
	}

	var s strings.Builder
	s.WriteString(compare.Markdown(a, b))
	problems := compare.Mismatches(a, b)
	if len(problems) == 0 {
		s.WriteString("\nFairness check passed: the manifests match on every field that must be equal.\n")
	} else {
		s.WriteString("\nFairness check FAILED. Do not publish a winner from this pair:\n")
		for _, p := range problems {
			fmt.Fprintf(&s, "- %s\n", p)
		}
	}
	if _, err := io.WriteString(stdout, s.String()); err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d fairness mismatches", len(problems))
	}
	return nil
}

// emit writes the JSON file if one was asked for, then stdout in the chosen
// format. Both JSON outputs come from one encoding so they cannot differ.
func emit(rep report.Report, cfg config.Config, stdout io.Writer) error {
	var js bytes.Buffer
	if err := report.WriteJSON(&js, rep); err != nil {
		return err
	}
	if cfg.Out != "" {
		if err := os.WriteFile(cfg.Out, js.Bytes(), 0o644); err != nil {
			return err
		}
	}
	if cfg.Format == "json" {
		_, err := stdout.Write(js.Bytes())
		return err
	}
	return report.WriteTable(stdout, rep)
}

// commit returns the VCS revision the Go toolchain embedded at build time,
// with "-dirty" appended if the tree had uncommitted changes.
func commit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := "unknown", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if dirty {
		rev += "-dirty"
	}
	return rev
}
