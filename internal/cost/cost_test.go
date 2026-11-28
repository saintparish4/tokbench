package cost

import (
	"math"
	"testing"
	"time"
)

func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestPerMillionMatchesThePlanFormula(t *testing.T) {
	// 1000 tok/s is 3.6M tokens per hour, so $3.60 per hour is $1 per 1M.
	usd, ok := PerMillion(3.60, 1000)
	if !ok || !near(usd, 1) {
		t.Errorf("PerMillion(3.60, 1000) = %v, %v; want 1, true", usd, ok)
	}
	// Half the throughput doubles the price.
	usd, ok = PerMillion(3.60, 500)
	if !ok || !near(usd, 2) {
		t.Errorf("PerMillion(3.60, 500) = %v, %v; want 2, true", usd, ok)
	}
}

func TestPerMillionNeedsPositiveInputs(t *testing.T) {
	for _, tc := range []struct{ hourly, rate float64 }{{0, 1000}, {4.59, 0}, {-1, 1000}, {4.59, -1}} {
		if usd, ok := PerMillion(tc.hourly, tc.rate); ok || usd != 0 {
			t.Errorf("PerMillion(%v, %v) = %v, %v; want 0, false", tc.hourly, tc.rate, usd, ok)
		}
	}
}

func TestSpendScalesWithTime(t *testing.T) {
	if got := Spend(4.59, 30*time.Minute); !near(got, 2.295) {
		t.Errorf("Spend(4.59, 30m) = %v, want 2.295", got)
	}
}
