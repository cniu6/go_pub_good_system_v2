package convert

import (
	"math"
	"testing"
)

func TestYuanToFen(t *testing.T) {
	for _, tc := range []struct {
		yuan float64
		fen  int64
	}{{0.01, 1}, {0.29, 29}, {16.01, 1601}, {19.99, 1999}, {99999999.99, 9999999999}} {
		if got, err := YuanToFen(tc.yuan); got != tc.fen || err != nil {
			t.Errorf("%v yuan: got %d, %v; want %d fen", tc.yuan, got, err, tc.fen)
		}
	}
	for _, amount := range []float64{0, -0.29, 0.001, 0.295, math.NaN(), math.Inf(1), math.MaxFloat64} {
		if _, err := YuanToFen(amount); err == nil {
			t.Errorf("unexpectedly accepted amount %v", amount)
		}
	}
}
