package domain

import "math"

// ToCents converts a decimal amount to whole cents; ok is false for more than two decimals.
func ToCents(amount float64) (cents int64, ok bool) {
	scaled := amount * 100
	rounded := math.Round(scaled)
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || math.Abs(scaled-rounded) > 1e-6 {
		return 0, false
	}
	return int64(rounded), true
}
