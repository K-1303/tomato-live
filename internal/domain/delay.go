package domain

import "time"

type DelayReason string

const (
	DelayAwaitingPayment  DelayReason = "AWAITING_PAYMENT"
	DelayRestaurantSlow   DelayReason = "RESTAURANT_SLOW"
	DelayNoRiderAvailable DelayReason = "NO_RIDER_AVAILABLE"
	DelayDeliverySlow     DelayReason = "DELIVERY_SLOW"
	DelayNone             DelayReason = "NONE"

	AwaitingPaymentThreshold = 2 * time.Minute
	RestaurantSlowThreshold  = 5 * time.Minute
	AcceptedSlowThreshold    = 20 * time.Minute
	NoRiderThreshold         = 2 * time.Minute
	DeliverySlowThreshold    = 15 * time.Minute
	PickedUpSlowThreshold    = 30 * time.Minute
)

type Timeline struct {
	Status      OrderStatus
	Paid        bool
	CreatedAt   time.Time
	PaidAt      *time.Time
	StatusSince time.Time
	AssignedAt  *time.Time
}

func ClassifyDelay(t Timeline, now time.Time) DelayReason {
	if t.Status == OrderDelivered || t.Status == OrderCancelled {
		return DelayNone
	}
	if t.Status == OrderPlaced && !t.Paid && now.Sub(t.CreatedAt) > AwaitingPaymentThreshold {
		return DelayAwaitingPayment
	}
	if t.Status == OrderPlaced && t.Paid && t.PaidAt != nil && now.Sub(*t.PaidAt) > RestaurantSlowThreshold {
		return DelayRestaurantSlow
	}
	if t.Status == OrderAccepted && now.Sub(t.StatusSince) > AcceptedSlowThreshold {
		return DelayRestaurantSlow
	}
	if t.Status == OrderReady && t.AssignedAt == nil && now.Sub(t.StatusSince) > NoRiderThreshold {
		return DelayNoRiderAvailable
	}
	if t.Status == OrderReady && t.AssignedAt != nil && now.Sub(*t.AssignedAt) > DeliverySlowThreshold {
		return DelayDeliverySlow
	}
	if t.Status == OrderPickedUp && now.Sub(t.StatusSince) > PickedUpSlowThreshold {
		return DelayDeliverySlow
	}
	return DelayNone
}
