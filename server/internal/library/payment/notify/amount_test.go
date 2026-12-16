package notify

import (
	"math"
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/model/entity"
)

func TestActualCovers(t *testing.T) {
	cases := []struct {
		name             string
		actual, required float64
		want             bool
	}{
		{name: "exact", actual: 100, required: 100, want: true},
		{name: "tolerance", actual: 99.996, required: 100, want: true},
		{name: "discounted shortfall", actual: 80, required: 100, want: false},
		{name: "zero receipt", actual: 0, required: 0, want: false},
		{name: "nan", actual: math.NaN(), required: 1, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ActualCovers(tc.actual, tc.required); got != tc.want {
				t.Fatalf("ActualCovers(%v,%v) = %v, want %v", tc.actual, tc.required, got, tc.want)
			}
		})
	}
}

func TestCheckAmount(t *testing.T) {
	tests := []struct {
		name         string
		totalAmount  float64
		actualAmount float64
		payAmount    float64
		wantErr      bool
	}{
		{name: "exact match", totalAmount: 10, actualAmount: 10, payAmount: 10},
		{name: "cent conversion", totalAmount: 10.01, actualAmount: 10.01, payAmount: 10.01},
		{name: "rounding tolerance", totalAmount: 10, actualAmount: 10, payAmount: 10.004},
		{name: "provider discount", totalAmount: 100, actualAmount: 80, payAmount: 100},
		{name: "full provider discount", totalAmount: 100, actualAmount: 0, payAmount: 100},
		{name: "wrong provider total", totalAmount: 99, actualAmount: 80, payAmount: 100, wantErr: true},
		{name: "actual above total", totalAmount: 100, actualAmount: 100.01, payAmount: 100, wantErr: true},
		{name: "missing provider total", totalAmount: 0, actualAmount: 0, payAmount: 100, wantErr: true},
		{name: "missing stored amount", totalAmount: 100, actualAmount: 80, payAmount: 0, wantErr: true},
		{name: "NaN total", totalAmount: math.NaN(), actualAmount: 80, payAmount: 100, wantErr: true},
		{name: "Inf total", totalAmount: math.Inf(1), actualAmount: 80, payAmount: 100, wantErr: true},
		{name: "NaN actual", totalAmount: 100, actualAmount: math.NaN(), payAmount: 100, wantErr: true},
		{name: "Inf actual", totalAmount: 100, actualAmount: math.Inf(-1), payAmount: 100, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckAmount(tt.totalAmount, tt.actualAmount, tt.payAmount)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckAmount(%v, %v, %v) error = %v, wantErr %v", tt.totalAmount, tt.actualAmount, tt.payAmount, err, tt.wantErr)
			}
		})
	}
}

func TestCheckBindings(t *testing.T) {
	if err := CheckBindings(consts.PayTypeAliPay, &entity.PayLog{PayType: consts.PayTypeAliPay}); err != nil {
		t.Fatalf("CheckBindings() error = %v", err)
	}

	if err := CheckBindings(consts.PayTypeWxPay, &entity.PayLog{PayType: consts.PayTypeAliPay}); err == nil {
		t.Fatal("CheckBindings() error = nil, want route pay type mismatch")
	}
	if err := CheckBindings(consts.PayTypeWxPay, nil); err == nil {
		t.Fatal("CheckBindings() error = nil, want missing payment log")
	}
}
