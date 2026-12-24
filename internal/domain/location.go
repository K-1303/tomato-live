package domain

import "time"

// A rider silent for this long is offline.
const RiderOnlineWindow = 60 * time.Second

type NearbyRider struct {
	ID         string
	DistanceKm float64
	Lat        float64
	Lng        float64
}

type Point struct{ Lat, Lng float64 }
