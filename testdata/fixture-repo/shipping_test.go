package shipping

import "testing"

func TestShippingThreshold(t *testing.T) {
	for _, tc := range []struct{ subtotal, want int }{
		{0, 10}, {99, 10}, {100, 0}, {101, 0},
	} {
		if got := ShippingCost(tc.subtotal); got != tc.want {
			t.Errorf("ShippingCost(%d) = %d; want %d", tc.subtotal, got, tc.want)
		}
	}
}
