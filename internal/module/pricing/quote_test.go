package pricing

import "testing"

// TestQuotePercent checks an affiliate voucher that gives a share of the sale price: the discount is
// rounded down to whole IDR and the total never drops below the minimum payable.
func TestQuotePercent(t *testing.T) {
	t.Parallel()
	p := Prices{Normal: 99000, Sale: 49000, MinPayable: 10000}
	tests := []struct {
		name         string
		percent      int
		wantDiscount int64
		wantTotal    int64
	}{
		{"ten percent", 10, 4900, 44100},
		{"rounds down", 33, 16170, 32830},
		{"clamped to minimum payable", 95, 39000, 10000},
		{"full voucher is free", 100, 49000, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v := &Voucher{Code: "RINA", DiscountPercent: tc.percent}
			discount, total := Quote(p, v)
			if discount != tc.wantDiscount || total != tc.wantTotal {
				t.Fatalf("Quote(%d%%) = discount %d, total %d; want %d, %d",
					tc.percent, discount, total, tc.wantDiscount, tc.wantTotal)
			}
		})
	}
}
