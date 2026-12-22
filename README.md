# tokbench

`tokbench` is one static Go binary that benchmarks any OpenAI-compatible
chat-completions endpoint: time to first token, inter-token latency and
tokens per second at p50/p95/p99 across a concurrency sweep, plus an
estimated cost per million output tokens from the GPU's hourly price.

Serving Qwen2.5-7B-Instruct on one H100 with 64 requests in flight, p99 time
to first token was 124.4 ms on Lambda and 198.8 ms on Runpod, throughput was
8662.0 and 8878.0 tok/s, and estimated cost per million output tokens was
$0.157 and $0.137 at the rates each cloud billed.

```bash
tokbench run --base-url "$ENDPOINT/v1" --model "$MODEL" \
  --concurrency 1,2,4,8,16,32,64 --duration 3m --warmup 1 \
  --prompt-tokens 512 --gen-tokens 256 --ignore-eos \
  --gpu-hourly-usd "$GPU_HOURLY_USD" --gpu-type H100 \
  --label my-run --out my-run.json
```

That is the sweep both clouds ran. `--ignore-eos` is a vLLM extension; leave
it off for servers that reject unknown fields.

## Results: Lambda H100 vs Runpod H100

**Lambda's `$/1M out` is 6.1% too low in this table.** The run was given
$4.59/h, but Lambda billed $4.89/h. The corrected column is under
[Cost and hardware](#cost-and-hardware). No other column depends on the rate.

| conc | run | reqs | errs | TTFT p50 ms | TTFT p95 ms | TTFT p99 ms | ITL p50 ms | ITL p95 ms | ITL p99 ms | tok/s total | $/1M out |
|---:|:---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | lambda-h100 | 114 | 0 | 13.4 | 22.2 | 22.3 | 6.2 | 6.3 | 6.3 | 161.3 | 7.906 |
| 1 | runpod-h100 | 117 | 0 | 35.3 | 45.2 | 45.9 | 5.9 | 6.4 | 6.8 | 166.0 | 7.346 |
| 2 | lambda-h100 | 226 | 0 | 17.3 | 19.3 | 19.8 | 6.2 | 6.3 | 6.4 | 321.1 | 3.971 |
| 2 | runpod-h100 | 234 | 0 | 49.7 | 56.9 | 59.5 | 5.9 | 6.4 | 6.9 | 332.2 | 3.671 |
| 4 | lambda-h100 | 448 | 0 | 17.7 | 20.0 | 20.9 | 6.2 | 6.3 | 6.4 | 636.1 | 2.004 |
| 4 | runpod-h100 | 464 | 0 | 56.6 | 61.4 | 64.2 | 5.9 | 6.3 | 6.7 | 656.0 | 1.859 |
| 8 | lambda-h100 | 880 | 0 | 20.7 | 21.1 | 28.3 | 6.4 | 6.5 | 6.8 | 1245.0 | 1.024 |
| 8 | runpod-h100 | 896 | 0 | 78.0 | 88.1 | 91.4 | 6.0 | 6.5 | 7.2 | 1270.7 | 0.960 |
| 16 | lambda-h100 | 1712 | 0 | 21.8 | 27.9 | 38.1 | 6.5 | 6.7 | 7.3 | 2427.3 | 0.525 |
| 16 | runpod-h100 | 1728 | 0 | 108.3 | 126.6 | 129.7 | 6.2 | 6.7 | 7.5 | 2444.2 | 0.499 |
| 32 | lambda-h100 | 3392 | 0 | 22.5 | 31.7 | 71.6 | 6.6 | 7.1 | 7.6 | 4795.7 | 0.266 |
| 32 | runpod-h100 | 3331 | 0 | 132.4 | 165.7 | 179.1 | 6.2 | 6.9 | 10.1 | 4729.3 | 0.258 |
| 64 | lambda-h100 | 6144 | 0 | 32.5 | 101.5 | 124.4 | 7.1 | 8.1 | 10.3 | 8662.0 | 0.147 |
| 64 | runpod-h100 | 6300 | 0 | 49.7 | 126.3 | 198.8 | 6.8 | 8.9 | 11.3 | 8878.0 | 0.137 |

- lambda-h100: H100 at $4.59/h, model Qwen/Qwen2.5-7B-Instruct, tokbench 0.1.0-rc.2, 2026-12-20, estimated sweep spend $1.63
- runpod-h100: H100 at $4.39/h, model Qwen/Qwen2.5-7B-Instruct, tokbench 0.1.0-rc.2, 2026-12-11, estimated sweep spend $1.56

Latencies are in milliseconds. `tok/s total` is all output tokens at that
concurrency divided by the level's wall time. `$/1M out` is derived from it
and the hourly price given to the run. Both manifests are in
[`runs/`](runs/), and this table is the output of:

```bash
tokbench compare runs/lambda-h100.json runs/runpod-h100.json
```

The fairness check passed: the two manifests match on binary version and
commit, model, GPU type, sweep, output length settings and prompt set.
Neither run was interrupted, every level used provider token counts, and mean
output length was the same. The check does not compare hourly prices, which
are expected to differ.

What the table shows:

- **Time to first token** was lower on Lambda at every level, at p50, p95 and
  p99. The widest gap in the median is at 32: 22.5 ms against 132.4 ms. The
  manifests do not show why.
- **Inter-token latency** was close. Runpod had the lower median at every
  level and Lambda the lower p99 at every level.
- **Throughput** is too close to call from one sweep each. Runpod was ahead at
  six levels and Lambda at 32. The largest gap is under 3.5% (321.1 against
  332.2 tok/s at 2), and two Runpod sweeps differed from each other by up to 1.9%
  (643.5 against 656.0 tok/s at 4, from
  [`runpod-h100-c1-16.json`](runs/runpod-h100-c1-16.json) and
  [`runpod-h100.json`](runs/runpod-h100.json)).
- **Neither GPU reached its limit.** Throughput was still climbing from 32 to
  64: 4795.7 to 8662.0 tok/s on Lambda, 4729.3 to 8878.0 on Runpod.

## Method

```
flags -> streaming client -> concurrency runner -> per-request metrics
      -> percentiles -> cost -> report + manifest
```

**Workload.** A fixed set of 16 prompts is generated from a seed. Each is a
short instruction followed by 512 common words, which the server counted as
572 prompt tokens on average on both clouds. Each request asks for at most 256
output tokens at temperature 0; with `--ignore-eos`, every completion in these
runs was exactly 256. The manifest records the seed and a SHA-256 of the
prompt set, so two runs can show they sent the same requests.

**Load.** At concurrency N, N workers each send a request, read the whole
stream, then send the next. Each level ran for three minutes; requests in
flight at the deadline finish and count. Before each level every worker sends
one unmeasured request, which opens the connections the level then reuses.
Failed requests are counted and never retried.

**Time to first token** is the time from sending the request to reading the
first stream chunk that carries text. The role-only chunk that opens an
OpenAI-style stream is not counted.

**Inter-token latency** is the gap between successive text-bearing chunks,
pooled across every request at a concurrency level. It is measured per chunk,
and here a chunk was almost always one token. `output_tokens` equals
`text_chunks` on Lambda from 1 to 32 and on Runpod from 1 to 8. Elsewhere
there were slightly fewer chunks than tokens: 57 fewer on Lambda at 64, and
254, 1,245 and 357 fewer on Runpod at 16, 32 and 64. The largest shortfall is
0.15% of that level's 852,736 tokens.

**Percentiles** use the nearest-rank method, so every reported value is one
that was actually measured, never an interpolation. With fewer than 100
samples p99 is the maximum; the `n` beside each summary in the JSON shows the
sample size. The smallest level here has 114 requests.

**Tokens.** Requests set `stream_options.include_usage`, and token counts are
the provider's own `usage.completion_tokens`. If a stream carries no usage,
`tokbench` counts its text chunks instead, labels that level `chunks` (or
`mixed`) in the JSON, and prints a warning under the table. That never
happened in these runs: `token_source` is `usage` at all seven levels on both
clouds.

**Cost.** Estimated dollars per million output tokens is

```
hourly GPU price / (tok/s total * 3600) * 1,000,000
```

It is an estimate from an hourly rate and measured throughput, not an invoice
line. It assumes the GPU stays that busy for the whole hour.

## Cost and hardware

| | Lambda | Runpod |
|---|---|---|
| GPU | 1 x H100 SXM | 1 x H100 SXM, Secure Cloud |
| Rate given to the run (`gpu_hourly_usd`) | $4.59/h (wrong) | $4.39/h |
| Rate billed (SPEND.md) | $4.89/h | $4.39/h |
| Model (`model`) | `Qwen/Qwen2.5-7B-Instruct` | `Qwen/Qwen2.5-7B-Instruct` |
| Server image | `vllm/vllm-openai:v0.34.0` | `vllm/vllm-openai:v0.34.0` |
| Sweep date, UTC (`started_at`) | 2026-12-20 | 2026-12-11 |
| Sweep wall time (`wall_s`) | 1277.5 s | 1277.1 s |
| Billed time (SPEND.md) | 32.1 min | 25.3 min |
| Billed spend (SPEND.md) | $2.61 | $1.85 |

Total billed GPU spend was **$5.87** of a hard $25 cap. That includes $1.41
for a first Runpod sweep that stopped at concurrency 16. Every charge is in
[`runs/SPEND.md`](runs/SPEND.md).

Both servers ran with `--generation-config vllm` and otherwise default
settings. `tokbench` ran on each GPU machine against `127.0.0.1`, so these
latencies contain no internet path.

Cost per million output tokens, with Lambda recomputed at the billed rate from
the same throughput:

| conc | lambda-h100 $/1M out, as run ($4.59) | lambda-h100 $/1M out, as billed ($4.89) | runpod-h100 $/1M out ($4.39) |
|---:|---:|---:|---:|
| 1 | 7.906 | 8.422 | 7.346 |
| 2 | 3.971 | 4.230 | 3.671 |
| 4 | 2.004 | 2.135 | 1.859 |
| 8 | 1.024 | 1.091 | 0.960 |
| 16 | 0.525 | 0.560 | 0.499 |
| 32 | 0.266 | 0.283 | 0.258 |
| 64 | 0.147 | 0.157 | 0.137 |

At the billed rates Runpod was 9.0% to 13.2% cheaper per million output
tokens. Most of that is its hourly rate, which is 10.2% lower.

## What broke

- **The Lambda price was wrong.** The run was given $4.59/h, which is Lambda's
  per-GPU price on its 8-GPU H100 instance. The 1-GPU instance used here is
  $4.89/h. The invoice caught it; the fairness check could not, because prices
  are expected to differ. The manifest is left as the run wrote it, and the
  correction is shown beside it.
- **Output length was nearly left to chance.** `compare` rejects a pair whose
  mean output lengths differ by more than 5%, and the first release candidate
  relied on the prompt alone to keep completions long. `--ignore-eos` was
  added before any paid run.
- **The first Runpod sweep stopped too early.** At concurrency 16 throughput
  was still at 93% of linear scaling, so the sweep was extended to 64 and run
  again on a second pod.
- **Lambda's Docker refused `--runtime nvidia`** with `unknown or invalid
  runtime name: nvidia`. `--gpus all` alone reaches the GPU there. The server
  arguments did not change.
- **The time-to-first-token gap is unexplained.** Runpod's median rose to
  132.4 ms at 32 and then fell to 49.7 ms at 64. The two hosts were not
  identical: Lambda is a VM running the image under Docker, a Runpod pod is
  the container itself, and the manifest does not record CPU, memory or
  driver.

No request failed on either cloud (12,916 on Lambda, 13,070 on Runpod), and no
stream was missing its usage field. More detail is in
[`runs/NOTES.md`](runs/NOTES.md).

## Limits

- OpenAI-compatible streaming chat-completions endpoints only.
- One prompt set, one model, and one full sweep per cloud, nine days apart.
  Only Runpod was swept twice, and only up to 16. Small differences between
  the two clouds are not evidence of anything.
- Two clouds, one GPU type each.
- The 16 prompts repeat, and vLLM caches prompt prefixes by default, so these
  times to first token are probably lower than varied traffic would see.
- Closed-loop load: latency with N requests in flight, not at a fixed arrival
  rate.
- Latency is measured next to the server. A remote caller also pays for the
  network.
- `$/1M out` covers GPU time at full load only: no storage, idle time or data
  transfer.
- It measures speed, not output quality.
- The whole comparison ran under a $25 GPU cap.

## Demo

TODO(run): link to the three-minute demo.

## Install

Download a binary for Linux, macOS or Windows (amd64 or arm64) from the
[releases page](https://github.com/saintparish4/tokbench/releases), or, with
Go 1.25 or newer:

```bash
go install github.com/saintparish4/tokbench/cmd/tokbench@latest
```

A `go install` build reports its version as `dev`, so use a release binary for
runs you plan to compare.

Pass the API key with `--api-key` or the `TOKBENCH_API_KEY` environment
variable. It is sent only as the `Authorization` header and is never written
to a report. `tokbench run -h` lists every flag.

## Development

```bash
go test -race ./...
golangci-lint run ./...
```

All tests run against an in-process stub server and need no GPU. To try the
CLI without one, start the stub in one terminal:

```bash
go run ./cmd/stubserver
```

and run a sweep in another:

```bash
go run ./cmd/tokbench run --base-url http://127.0.0.1:8080/v1 --model stub \
  --concurrency 1,2,4 --duration 5s --gen-tokens 32
```

Numbers from the stub describe its configured delays, not any real system.

## License

MIT. See [LICENSE](LICENSE).
