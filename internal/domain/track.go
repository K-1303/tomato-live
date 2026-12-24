package domain

type TrackEventType string

const (
	TrackStatus   TrackEventType = "status"   // order status or assigned rider changed
	TrackLocation TrackEventType = "location" // the assigned rider moved
)

// TrackEvent is what the order and location usecases publish on an order's channel.
type TrackEvent struct {
	Type    TrackEventType `json:"type"`
	Status  OrderStatus    `json:"status,omitempty"`
	RiderID string         `json:"rider_id,omitempty"`
	Lat     float64        `json:"lat,omitempty"`
	Lng     float64        `json:"lng,omitempty"`
}

// TrackUpdate is what a customer receives: an event plus the ETA worked out from it.
// ETASeconds is nil until a rider is assigned and has reported a position.
type TrackUpdate struct {
	Type       string
	Status     OrderStatus
	RiderID    string
	Rider      *Point
	ETASeconds *int
}

func (s OrderStatus) Terminal() bool { return s == OrderDelivered || s == OrderCancelled }
