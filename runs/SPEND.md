# GPU spend log

Hard cap: $25.00 (directive/buildplan.md section 7). Amounts are what each
provider billed, read from its billing records on the date shown below the
table. They include boot, model load and teardown, so each is larger than the
sweep-only `est_gpu_spend_usd` in the matching manifest.

| Date | Cloud | Instance | Launched (UTC) | Terminated (UTC) | Billed min | Rate $/h | Billed $ | Running total $ | Purpose |
|---|---|---|---|---|---:|---:|---:|---:|---|
| 2026-12-11 | Runpod | 1 x H100 SXM, Secure, US-MO-1 | 00:48:20 | 01:07:30 | 19.2 | 4.39 | 1.41 | 1.41 | First sweep, concurrency 1-16 (`runpod-h100-c1-16.json`). Superseded: the GPU was still scaling at 16. |
| 2026-12-11 | Runpod | 1 x H100 SXM, Secure, US-MO-1 | 01:19:37 | 01:44:52 | 25.3 | 4.39 | 1.85 | 3.26 | Rerun, concurrency 1-64 (`runpod-h100.json`). The run used in the comparison. |
| 2026-12-20 | Lambda | 1 x H100 SXM | not on invoice | not on invoice | 32.1 | 4.89 | 2.61 | 5.87 | Sweep, concurrency 1-64 (`lambda-h100.json`). The run used in the comparison. |

- Runpod: launch and terminate times from the account audit log, billed time
  and amount from the pod billing records, both read 2026-12-21. Amounts are
  GPU plus container disk (under $0.01 per pod).
- Lambda: billed time, rate and amount from the paid invoice dated 2026-12-21
  (32.0823 minutes at $0.0815 per minute, which is $4.89/h). The invoice gives
  no launch or terminate time. The manifest was copied off the instance at
  15:16 UTC, so billing ended no earlier than that.
- The Lambda manifest says $4.59/h, not $4.89. See "The Lambda hourly rate is
  wrong in the manifest" in `NOTES.md`.
