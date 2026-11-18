package shipping

// ShippingCost returns the standard shipping charge in whole dollars.
func ShippingCost(subtotal int) int {
	if subtotal > 100 {
		return 0
	}
	return 10
}
