package stats

import (
	"slices"
	"testing"
)

func oneTo(n int) []float64 {
	xs := make([]float64, n)
	for i := range xs {
		xs[i] = float64(i + 1)
	}
	return xs
}

func TestSummarizeUsesNearestRank(t *testing.T) {
	s := Summarize(oneTo(100))
	want := Summary{N: 100, Min: 1, P50: 50, P95: 95, P99: 99, Max: 100, Mean: 50.5}
	if s != want {
		t.Errorf("got %+v, want %+v", s, want)
	}
}

func TestSummarizeSmallSampleTailIsTheMaximum(t *testing.T) {
	s := Summarize(oneTo(20))
	if s.P50 != 10 || s.P95 != 19 || s.P99 != 20 {
		t.Errorf("got p50 %v, p95 %v, p99 %v; want 10, 19, 20", s.P50, s.P95, s.P99)
	}
}

func TestSummarizeSingleValue(t *testing.T) {
	s := Summarize([]float64{7})
	want := Summary{N: 1, Min: 7, P50: 7, P95: 7, P99: 7, Max: 7, Mean: 7}
	if s != want {
		t.Errorf("got %+v, want %+v", s, want)
	}
}

func TestSummarizeEmptyIsZero(t *testing.T) {
	if s := Summarize(nil); s != (Summary{}) {
		t.Errorf("got %+v, want the zero Summary", s)
	}
}

func TestSummarizeSortsACopy(t *testing.T) {
	xs := []float64{3, 1, 2}
	s := Summarize(xs)
	if s.Min != 1 || s.P50 != 2 || s.Max != 3 {
		t.Errorf("unsorted input: got %+v", s)
	}
	if !slices.Equal(xs, []float64{3, 1, 2}) {
		t.Errorf("input was modified: %v", xs)
	}
}

func TestPercentileClampsRank(t *testing.T) {
	sorted := []float64{1, 2, 3}
	if got := Percentile(sorted, 0); got != 1 {
		t.Errorf("p0 = %v, want the minimum", got)
	}
	if got := Percentile(sorted, 100); got != 3 {
		t.Errorf("p100 = %v, want the maximum", got)
	}
}
