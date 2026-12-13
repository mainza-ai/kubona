package stats

import (
	"math"
	"testing"
)

func TestClopperPearsonKnownIntervals(t *testing.T) {
	lo, hi, ok := ClopperPearson(50, 100, 0.95)
	if !ok {
		t.Fatal("interval not computed")
	}
	if math.Abs(lo-0.3983) > 0.002 || math.Abs(hi-0.6017) > 0.002 {
		t.Fatalf("50/100 = [%.4f, %.4f], want ~[0.3983, 0.6017]", lo, hi)
	}
	lo, hi, ok = ClopperPearson(0, 100, 0.95)
	if !ok || lo != 0 || math.Abs(hi-0.0362) > 0.002 {
		t.Fatalf("0/100 = [%.4f, %.4f], want [0, ~0.0362]", lo, hi)
	}
	if _, _, ok := ClopperPearson(5, 4, 0.95); ok {
		t.Fatal("errors > shots must refuse")
	}
}

func TestRequiredShotsForHalfWidth(t *testing.T) {
	shots := RequiredShotsForHalfWidth(0.05, 0.01, 0.95)
	if shots < 100 || shots > 100000 {
		t.Fatalf("required shots = %d, want a plausible positive count", shots)
	}
	lo, hi, ok := ClopperPearson(int64(math.Round(0.05*float64(shots))), shots, 0.95)
	if !ok {
		t.Fatal("interval not computed")
	}
	if (hi-lo)/2 > 0.011 {
		t.Fatalf("required shots %d still gives half-width %.4f", shots, (hi-lo)/2)
	}
	if RequiredShotsForHalfWidth(0, 0.01, 0.95) != -1 || RequiredShotsForHalfWidth(0.5, 0, 0.95) != -1 {
		t.Fatal("invalid inputs must return -1")
	}
}
