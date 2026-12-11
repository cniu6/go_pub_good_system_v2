package ratelimit

import "testing"

func TestBucketTTLMillis(t *testing.T) {
	tests := []struct {
		name  string
		rate  float64
		burst int64
		want  int64
	}{
		{name: "default bucket", rate: 5, burst: 10, want: 62_000},
		{name: "fractional rate", rate: 0.00149, burst: 1, want: 731_141},
		{name: "minimum rate and maximum burst", rate: 0.001, burst: 1_000_000_000, want: 1_000_000_000_060_000},
		{name: "maximum rate and minimum burst", rate: 1_000_000, burst: 1, want: 60_001},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bucketTTLMillis(test.rate, test.burst); got != test.want {
				t.Fatalf("bucketTTLMillis(%v, %d) = %d, want %d", test.rate, test.burst, got, test.want)
			}
		})
	}
}
