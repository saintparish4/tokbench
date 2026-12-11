# tokbench

`tokbench` is a small Go CLI that measures how fast an OpenAI-compatible
chat-completions endpoint streams under load: time to first token,
inter-token latency and throughput at each concurrency level, with p50, p95
and p99, and an estimated cost per million output tokens. It builds to one
static binary and has no third-party dependencies.

The goal is a tool that answers two questions about any such endpoint: how
fast is it at the tail under load, and what does a million tokens cost on the
GPU serving it?

## Status

The measurement, sweep, report and comparison work. Release packaging does
not exist yet.

| Piece | State |
|---|---|
| Streaming client, TTFT, inter-token latency, tok/s | Works |
| Seeded, reproducible prompt set | Works |
| Stub endpoint for tests and local runs | Works |
| Concurrency sweep with p50/p95/p99 per level | Works |
| Cost per 1M output tokens from a GPU hourly price | Works |
| JSON report with a run manifest, and a table | Works |
| Side-by-side comparison of two runs, with a fairness check | Works |
| Release binaries and CI | Planned |

There are no benchmark results in this repository yet. None will be added
until they come from a real run with its manifest committed beside them.

## Quick start

Needs Go 1.25 or newer.

```bash
git clone https://github.com/saintparish4/tokbench.git
cd tokbench
go build -o tokbench ./cmd/tokbench
```

Try it against the built-in stub, which needs no model and no GPU:

```bash
go run ./cmd/stubserver &
./tokbench run --base-url http://127.0.0.1:8080/v1 --model stub \
  --concurrency 1,2,4 --duration 10s --gen-tokens 32
kill %1
```

Against a real endpoint, pass its base URL (ending in `/v1`), a model name it
serves, and the GPU's hourly price if you want a cost column:

```bash
export TOKBENCH_API_KEY=your-key        # omit for servers without auth
./tokbench run --base-url https://your-endpoint.example/v1 --model your-model \
  --concurrency 1,2,4,8,16 --gpu-type H100 --gpu-hourly-usd 2.49 \
  --label my-h100 --out my-h100.json
```

Progress goes to stderr, one line per finished level. The report goes to
stdout, as a table by default or as JSON with `--format json`. `--out` also
writes the JSON to a file; the file and JSON on stdout come from one encoding,
so they cannot differ.

## The report

The table opens with one line naming the version, label, model, endpoint
host, GPU and hourly price, then has one row per concurrency level:

| Column | Meaning |
|---|---|
| `conc` | Requests kept in flight at this level |
| `reqs` / `errs` | Measured requests that finished, and that failed |
| `ttft p50/p95/p99` | Time to first token, in ms |
| `itl p50/p95/p99` | Inter-token latency, in ms, across every gap in the level |
| `req tok/s p50` | Median output tokens per second as one caller saw it |
| `tok/s total` | All output tokens at this level over the level's wall time |
| `$/1M out` | Estimated USD per million output tokens; `n/a` without a price |

Warnings follow the table when a level counted tokens from chunks instead of
provider usage, or when the run was interrupted.

The JSON is the record. Its `manifest` names everything needed to judge or
repeat the run: tool version and commit (with `-dirty` for an unclean tree),
start time, label, endpoint host, model, GPU type and hourly price, the sweep
settings, the prompt set's seed and SHA-256, total wall time and estimated
GPU spend. It never contains the API key or the full base URL. Each entry in
`levels` carries the full summaries (n, min, p50, p95, p99, max, mean) behind
the table's columns, plus token counts, the token source and a count of each
kind of error.

## Comparing two runs

```bash
./tokbench compare cloud-a.json cloud-b.json
```

prints one Markdown table with both runs side by side at each concurrency
level, a line of provenance for each run, and a fairness verdict.

A comparison is only worth publishing if the two runs differ in the cloud and
nothing else. `compare` fails, lists every reason, and exits non-zero if the
runs differ in any of:

- binary version or commit
- model or GPU type
- concurrency levels, requests or duration per level, or warmup
- prompt length target, `--gen-tokens`, `--ignore-eos`, number of prompts,
  seed or the prompt set's hash

It also fails if both runs have the same name (give each a distinct
`--label`), if either run was interrupted, if any level counted tokens from
chunks instead of provider usage, or if the two runs' mean output lengths at
any level are more than 5% apart. Hourly price and label are expected to
differ and are never flagged. The table is printed either way, so you can see
what differed.

## How it measures

**Load** is a closed loop. At concurrency N, N workers each send a request,
wait for the whole stream, then send the next. A level ends when `--requests`
have been started or `--duration` has passed, whichever comes first. Requests
still in flight at the deadline run to completion and are counted, because
dropping them would discard exactly the slow requests a tail percentile exists
to show. A level's wall time therefore runs slightly past `--duration`.

**Warmup**: before each level, every worker sends `--warmup` unmeasured
requests. That opens the connections the level will reuse, and it fails the
run fast on a dead endpoint instead of producing a level of errors.

**Time to first token** ends at the first stream chunk whose delta has
non-empty `content`, `reasoning_content` or `reasoning`. OpenAI-style streams
open with a role-only chunk that carries no text; counting it would report
the server's header flush as a token.

**Inter-token latency** is the gap between successive text-bearing chunks.
Each chunk is timestamped when its line is read, before the JSON is decoded.
A server may put more than one token in a chunk, so this is a per-chunk
figure. Comparing `output_tokens` with `text_chunks` in the JSON shows when
that is happening.

**Percentiles** use the nearest-rank method, so every reported value is one
that was actually measured, never an interpolation. With fewer than 100
samples p99 is the maximum; the JSON carries `n` so you can see when.

**Token counts** come from the provider. Requests set
`stream_options.include_usage`, and the count is `usage.completion_tokens`
from the stream. If the stream carries no usage, `tokbench` counts text
chunks instead and records the source as `chunks` rather than `usage`, so the
two are never mixed silently.

**Cost** is derived from `tok/s total`, not per-request tok/s, because the GPU
is billed while it serves every stream at once:

```
$/1M output tokens = hourly price / (tok/s total * 3600) * 1,000,000
```

It is an estimate from a listed hourly rate and measured throughput, not an
invoice line: it assumes the GPU stays busy at that throughput and ignores
idle time, storage and data transfer.

**Prompts** are generated from a seed: a fixed instruction followed by
`--prompt-tokens` common short words, `--prompts` distinct prompts in all.
Request i sends prompt i modulo the set size. The same seed always gives the
same prompts. The length is a word-count target, not an exact token count;
the provider's own count is what gets reported.

**Failures are not retried.** A stream that ends without `data: [DONE]` is an
error, so a truncated response cannot pass as a short one. After a failure a
worker pauses briefly so a dead endpoint is not hammered in a tight loop.

**Interrupts**: Ctrl-C stops the sweep. The levels that finished are still
reported, the manifest is marked interrupted, and the level in progress is
dropped.

## Flags

`tokbench run -h` prints the full list.

| Flag | Default | Meaning |
|---|---|---|
| `--base-url` | required | Base URL ending in `/v1` |
| `--model` | required | Model name sent in each request |
| `--api-key` | `$TOKBENCH_API_KEY` | Bearer token, sent only as the `Authorization` header |
| `--concurrency` | 1 | Comma-separated levels, run in order, e.g. `1,2,4,8,16` |
| `--requests` | 0 | Measured requests per level; 0 means no cap |
| `--duration` | 1m | Time per level; 0 means no limit (set this or `--requests`) |
| `--warmup` | 1 | Unmeasured requests per worker before each level |
| `--timeout` | 2m | Per-request timeout |
| `--prompt-tokens` | 512 | Target prompt length in words |
| `--gen-tokens` | 256 | `max_tokens` for each completion |
| `--ignore-eos` | off | Send vLLM's `ignore_eos` so every completion runs to `--gen-tokens`; leave off for servers that reject unknown fields |
| `--prompts` | 16 | Distinct prompts in the set |
| `--seed` | 1 | Seed for the prompt set and for each request |
| `--gpu-hourly-usd` | 0 | GPU price per hour; 0 leaves the cost column empty |
| `--gpu-type` | none | GPU type recorded in the manifest, e.g. `H100` |
| `--label` | none | Run name recorded in the manifest, e.g. `lambda-h100` |
| `--format` | table | Stdout format: `table` or `json` |
| `--out` | none | Also write the JSON report to this file |

`tokbench compare A.json B.json` compares two reports written by `--out`.
`tokbench version` prints the version.

## The stub server

`cmd/stubserver` is a fake endpoint for development. It streams one text
chunk per requested token with delays you choose, so you can check that the
numbers `tokbench` prints match the numbers you configured.

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:8080` | Listen address |
| `-first` | 200ms | Delay before the first text chunk |
| `-gap` | 20ms | Delay between later text chunks |
| `-omit-usage` | false | Leave out the usage chunk, to exercise the fallback |

Numbers measured against the stub describe those flags, not any real system.

## Layout

```
cmd/tokbench      the CLI
cmd/stubserver    the fake endpoint, as a command
internal/config   flags and validation
internal/prompt   the seeded prompt set
internal/client   the streaming request and its raw timeline
internal/metrics  timeline to TTFT, gaps and tok/s
internal/runner   the closed-loop concurrency sweep
internal/stats    nearest-rank percentile summaries
internal/cost     hourly price to USD per 1M tokens
internal/report   the JSON manifest and the table
internal/compare  the side-by-side table and the fairness check
internal/stub     the fake endpoint, as an http.Handler
```

## Development

```bash
go test -race ./...
golangci-lint run ./...
```

Every test runs against the in-process stub. Nothing needs a GPU, a model or
a network.

## Limits

- OpenAI-compatible chat completions only. No other protocols and no
  provider SDKs.
- It measures speed, not output quality.
- Closed-loop load only: it measures latency with N requests in flight, not
  at a fixed arrival rate.
- Cost is an estimate from a listed hourly price, not a bill.
