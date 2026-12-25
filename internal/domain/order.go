package domain

import (
	"regexp"
	"time"
)

type OrderStatus string

const (
	OrderPlaced    OrderStatus = "PLACED"
	OrderAccepted  OrderStatus = "ACCEPTED"
	OrderReady     OrderStatus = "READY"
	OrderPickedUp  OrderStatus = "PICKED_UP"
	OrderDelivered OrderStatus = "DELIVERED"
	OrderCancelled OrderStatus = "CANCELLED"
)

func (s OrderStatus) Valid() bool {
	switch s {
	case OrderPlaced, OrderAccepted, OrderReady, OrderPickedUp, OrderDelivered, OrderCancelled:
		return true
	}
	return false
}

type OrderItem struct {
	Name       string
	Qty        int
	PriceCents int64
}

type Order struct {
	ID           string
	CustomerID   string
	RestaurantID string
	RiderID      string // empty until assigned
	Status       OrderStatus
	TotalCents   int64
	Items        []OrderItem
	DropLat      float64
	DropLng      float64
	Paid         bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DelayReason  DelayReason
}

func TotalCents(items []OrderItem) int64 {
	var total int64
	for _, it := range items {
		total += int64(it.Qty) * it.PriceCents
	}
	return total
}

// HasParticipant: the order's customer, restaurant, assigned rider, or an admin.
func (o Order) HasParticipant(p Principal) bool {
	switch p.Role {
	case RoleAdmin:
		return true
	case RoleCustomer:
		return p.UserID == o.CustomerID
	case RoleRestaurant:
		return p.UserID == o.RestaurantID
	case RoleRider:
		return o.RiderID != "" && p.UserID == o.RiderID
	}
	return false
}

// Legal moves and the roles that may make them. Ownership is checked with HasParticipant.
var transitions = map[OrderStatus]map[OrderStatus][]Role{
	OrderPlaced: {
		OrderAccepted:  {RoleRestaurant},
		OrderCancelled: {RoleCustomer, RoleRestaurant, RoleAdmin},
	},
	OrderAccepted: {
		OrderReady:     {RoleRestaurant},
		OrderCancelled: {RoleRestaurant, RoleAdmin},
	},
	OrderReady: {
		OrderPickedUp:  {RoleRider},
		OrderCancelled: {RoleAdmin},
	},
	OrderPickedUp: {
		OrderDelivered: {RoleRider},
	},
}

// CheckTransition: an illegal move is ErrConflict, a legal move by the wrong role is ErrForbidden.
func CheckTransition(from, to OrderStatus, role Role) error {
	allowed, legal := transitions[from][to]
	if !legal {
		return NewError(ErrConflict, "an order cannot move from %s to %s", from, to)
	}
	for _, r := range allowed {
		if r == role {
			return nil
		}
	}
	return NewError(ErrForbidden, "role %s cannot move an order from %s to %s", role, from, to)
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func IsUUID(s string) bool { return uuidPattern.MatchString(s) }
