// Package stats reduces a list of measurements to the summary tokbench
// reports: count, min, p50, p95, p99, max and mean.
//
// Percentiles use the nearest-rank method: the p-th percentile of n sorted
// values is the value at rank ceil(p*n/100), counting from 1. Every result is
// therefore a value that was actually measured, never an interpolation. With
// fewer than 100 samples p99 is the maximum; Summary carries N so a reader
// can see when that is the case.
package stats

import (
	"math"
	"slices"
)

// Summary describes one set of measurements. The zero value means no data
type Summary struct {
	N    int     `json:"n"`
	Min  float64 `json:"min"`
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Max  float64 `json:"max"`
	Mean float64 `json:"mean"`
}

// Summarize computes a Summary without modifying xs
func Summarize(xs []float64) Summary {
	if len(xs) == 0 {
		return Summary{}
	}
	sorted := slices.Clone(xs)
	slices.Sort(sorted)
	sum := 0.0
	for _, x := range sorted {
		sum += x
	}
	return Summary{
		N:    len(sorted),
		Min:  sorted[0],
		P50:  Percentile(sorted, 50),
		P95:  Percentile(sorted, 95),
		P99:  Percentile(sorted, 99),
		Max:  sorted[len(sorted)-1],
		Mean: sum / float64(len(sorted)),
	}
}

// Percentile returns the nearest-rank -p-th percentile of an ascending slice
// It returns 0 for an empty slice
func Percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	// Multiply before dividing: p*n is exact for whole p. p/100 is not
	rank := int(math.Ceil(p * float64(len(sorted)) / 100))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1]
}
