package domain

import "math"

const (
	detourFactor = 1.3 // road distance as a multiple of the straight line
	speedKmh     = 25.0
)

func DistanceKm(lat1, lng1, lat2, lng2 float64) float64 {
	const earthKm = 6371.0
	rad := math.Pi / 180
	dLat, dLng := (lat2-lat1)*rad, (lng2-lng1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return earthKm * 2 * math.Asin(math.Sqrt(a))
}

// ETASeconds: straight-line distance × 1.3 at 25 km/h. Before pickup the rider still has
// to visit the restaurant on the way to the customer.
func ETASeconds(rider, restaurant, drop Point, pickedUp bool) int {
	km := DistanceKm(rider.Lat, rider.Lng, drop.Lat, drop.Lng)
	if !pickedUp {
		km = DistanceKm(rider.Lat, rider.Lng, restaurant.Lat, restaurant.Lng) +
			DistanceKm(restaurant.Lat, restaurant.Lng, drop.Lat, drop.Lng)
	}
	return int(math.Round(km * detourFactor / speedKmh * 3600))
}
