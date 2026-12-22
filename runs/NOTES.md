# Run notes

Notes on the two sweeps in `compare.md`: `lambda-h100.json` (2026-12-20) and
`runpod-h100.json` (2026-12-11). Every figure is from those manifests, from
`runpod-h100-c1-16.json`, or from the server logs at the time.

## Model and image

Both clouds served `Qwen/Qwen2.5-7B-Instruct` from the
`vllm/vllm-openai:v0.34.0` image with the same server arguments, `--model
Qwen/Qwen2.5-7B-Instruct --generation-config vllm`. The model is not gated, so
no token was needed, and it is small enough to download and load in a few
minutes of billed time (14.29 GiB on the GPU, per vLLM's log on Runpod). The
image tag was pinned because the runs were nine days apart and `latest` could
have changed between them. `--generation-config vllm` stops the model
repository's own sampling defaults from being applied.

## What failed or surprised

**No request failed.** 12,916 measured requests on Lambda and 13,070 on
Runpod, 0 errors, and provider usage arrived at every level.

**Output length was nearly left to chance.** `compare` rejects a pair whose
mean output lengths differ by more than 5%, and the first release candidate
relied on the prompt to keep completions long. `--ignore-eos` was added in
`v0.1.0-rc.2`, before any paid run. Mean output is exactly 256 tokens at every
level on both clouds.

**The first Runpod sweep stopped too early.** It ran concurrency 1 to 16 and
throughput was still at 93% of linear scaling at 16. The sweep was extended to
64 and rerun, which cost a second pod. It still did not find the limit: from
32 to 64, throughput rose 1.81x on Lambda and 1.88x on Runpod. Saturation for
this model on one H100 is somewhere above 64.

**Lambda's Docker refused `--runtime nvidia`** with `unknown or invalid
runtime name: nvidia`. On that image the GPU is reached with `--gpus all`
alone. Dropping the flag fixed it in under a minute.

**Time to first token is the one large difference, and it is unexplained.**
Runpod's median was 2.6x Lambda's at concurrency 1 (35.3 ms against 13.4 ms)
and 5.9x at 32 (132.4 ms against 22.5 ms), then fell to 1.5x at 64 (49.7 ms
against 32.5 ms). Runpod's drop from 32 to 64 is odd in itself. Neither
manifest holds anything that would show the cause. In a whole request it is
small: at 32, a 256-token completion takes about 1.7 s on both clouds.

**Throughput is close to a tie.** Runpod was 0.7% to just under 3.5% faster at six levels
and Lambda 1.4% faster at 32. Runpod's own two sweeps, on the same machine half
an hour apart, differed by up to 1.9% in throughput and 12% in median time to
first token over levels 1 to 16. So the throughput gap is about the size of
run-to-run variation, and the time-to-first-token gap is well outside it.

## The Lambda hourly rate is wrong in the manifest

The Lambda sweep was run with `--gpu-hourly-usd 4.59`. The invoice charged
$0.0815 per minute, which is $4.89/h. Lambda's pricing page (read 2026-12-21)
lists H100s at $4.59 per GPU on the 8-GPU instance and $4.89 on the 1-GPU
instance used here; the plan had picked up the 8-GPU figure. Runpod's $4.39
matches what it billed.

The rate feeds only two outputs, cost per million tokens and estimated sweep
spend. Latency, throughput and token counts do not use it. The manifest is left
as the run wrote it, and `compare` does not check the rate because it is
expected to differ between clouds, so `compare.md` understates Lambda's cost by
6.1%. At the billed rate:

| conc | lambda-h100 $/1M out, as run ($4.59) | lambda-h100 $/1M out, as billed ($4.89) | runpod-h100 $/1M out ($4.39) |
|---:|---:|---:|---:|
| 1 | 7.906 | 8.422 | 7.346 |
| 2 | 3.971 | 4.230 | 3.671 |
| 4 | 2.004 | 2.135 | 1.859 |
| 8 | 1.024 | 1.091 | 0.960 |
| 16 | 0.525 | 0.560 | 0.499 |
| 32 | 0.266 | 0.283 | 0.258 |
| 64 | 0.147 | 0.157 | 0.137 |

Lambda's estimated sweep spend becomes $1.74 instead of $1.63. Runpod's cost
per million tokens is 9.0% to 13.2% lower at the billed rates, most of it from
the hourly rate, which is 10.2% lower.

## Output tokens and text chunks

`output_tokens` minus `text_chunks` at each level:

| conc | lambda-h100 | runpod-h100 |
|---:|---:|---:|
| 1 | 0 | 0 |
| 2 | 0 | 0 |
| 4 | 0 | 0 |
| 8 | 0 | 0 |
| 16 | 0 | 254 |
| 32 | 0 | 1,245 |
| 64 | 57 | 357 |

The worst case, Runpod at 32, is 0.15% of that level's 852,736 tokens. vLLM
sent one token per chunk almost everywhere, so the inter-token latency here
really is per token and not per group of tokens.

Delivery was less even on Runpod. Its shortest gaps are a few microseconds at
16 and 32 (chunks arriving together), and its longest gap is larger than
Lambda's at every level. The medians are not affected much; the tail is, most
visibly at 32 (p99 of 10.1 ms against 7.6 ms).

## What was not identical

- **How the container started.** Lambda is a VM, so vLLM ran under `docker run
  --gpus all --ipc=host`. A Runpod pod is itself the container, created from
  the same image with the same arguments.
- **The host.** CPU, memory, driver and region are not in the manifest, so the
  comparison cannot rule them out as the reason for the time-to-first-token
  gap. The GPU name matched: `nvidia-smi` said `NVIDIA H100 80GB HBM3` on both.
- **The day.** One sweep per cloud at 1 to 64, nine days apart.

One thing was the same on both but affects how to read the numbers. vLLM's
prefix cache is on by default (Runpod's log confirms it; Lambda's was not
checked, but ran the same image and arguments) and the sweep cycles through 16
prompts. Most prompts after the first pass were probably served from cache, so
these times to first token are lower than varied real traffic would see.
