package domain

import (
	"math"
	"testing"
)

const kmPerDegLat = 111.195

func north(km float64) Point { return Point{Lat: 12.97 + km/kmPerDegLat, Lng: 77.59} }

func TestDistanceKm(t *testing.T) {
	if d := DistanceKm(12.97, 77.59, 12.97, 77.59); d != 0 {
		t.Fatalf("same point: %v", d)
	}
	a, b := north(0), north(10)
	if d := DistanceKm(a.Lat, a.Lng, b.Lat, b.Lng); math.Abs(d-10) > 0.01 {
		t.Fatalf("10 km north: got %v", d)
	}
	if d1, d2 := DistanceKm(1, 2, 3, 4), DistanceKm(3, 4, 1, 2); math.Abs(d1-d2) > 1e-9 {
		t.Fatalf("not symmetric: %v vs %v", d1, d2)
	}
}

func TestETASecondsIs1Point3TimesTheDistanceAt25KmH(t *testing.T) {
	// 10 km × 1.3 ÷ 25 km/h = 31.2 minutes
	const want = 1872
	tests := []struct {
		name                string
		rider, rest, drop   Point
		pickedUp            bool
		wantSeconds, within int
	}{
		{"picked up: straight to the customer", north(0), north(5), north(10), true, want, 2},
		{"before pickup: via the restaurant on the way", north(0), north(5), north(10), false, want, 2},
		{"before pickup: the detour counts", north(5), north(0), north(10), false, int(math.Round(15 * 1.3 / 25 * 3600)), 2}, // 5 km back, then 10 km
		{"already at the customer", north(10), north(5), north(10), true, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ETASeconds(tc.rider, tc.rest, tc.drop, tc.pickedUp)
			if math.Abs(float64(got-tc.wantSeconds)) > float64(tc.within) {
				t.Fatalf("got %d s, want %d s", got, tc.wantSeconds)
			}
		})
	}
}
