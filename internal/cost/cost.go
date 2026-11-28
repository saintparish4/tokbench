// Package cost converts a GPU's hourly price and a measured throughput into
// dollars per million tokens.
//
// The formula is the one in directive/buildplan.md section 3:
//
//	usd per 1M tokens = hourly price / (tokens per second * 3600) * 1,000,000
//
// It is an estimate from a listed hourly rate and measured throughput, not an
// invoice line: it assumes the GPU is busy at that throughput for the whole
// hour and it ignores storage, idle time and data transfer.
package cost

import "time"

// PerMillion returns the estimated USD per one million tokens. ok is false
// when either input is not positive, because there is then no meaningful
// price to report
func PerMillion(hourlyUSD, tokPerSec float64) (usd float64, ok bool) {
	if hourlyUSD <= 0 || tokPerSec <= 0 {
		return 0, false
	}
	return hourlyUSD / (tokPerSec * 3600) * 1e6, true
}

// Spend returns what d of GPU time costs at hourlyUSD
func Spend(hourlyUSD float64, d time.Duration) float64 {
	return hourlyUSD * d.Hours()
}
