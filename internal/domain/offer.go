package domain

import "time"

type OfferStatus string

const (
	OfferPending   OfferStatus = "PENDING"
	OfferAccepted  OfferStatus = "ACCEPTED"
	OfferExpired   OfferStatus = "EXPIRED"
	OfferCancelled OfferStatus = "CANCELLED" // the order was cancelled first
)

const (
	OfferTTL         = 30 * time.Second // time a rider has to accept
	DispatchRadiusKm = 5.0
	// A rider who let an offer lapse is skipped for this long; after that they may be offered the order again.
	OfferRetryAfter = 5 * time.Minute
)

type Offer struct {
	ID        string
	OrderID   string
	RiderID   string
	Status    OfferStatus
	ExpiresAt time.Time
}

// Open reports whether the rider can still accept at now.
func (o Offer) Open(now time.Time) bool {
	return o.Status == OfferPending && now.Before(o.ExpiresAt)
}
