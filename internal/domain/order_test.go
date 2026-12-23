package domain

import (
	"errors"
	"testing"
)

// Written independently of the production table, so a typo in either shows up.
var legalMoves = map[[2]OrderStatus][]Role{
	{OrderPlaced, OrderAccepted}:    {RoleRestaurant},
	{OrderPlaced, OrderCancelled}:   {RoleCustomer, RoleRestaurant, RoleAdmin},
	{OrderAccepted, OrderReady}:     {RoleRestaurant},
	{OrderAccepted, OrderCancelled}: {RoleRestaurant, RoleAdmin},
	{OrderReady, OrderPickedUp}:     {RoleRider},
	{OrderReady, OrderCancelled}:    {RoleAdmin},
	{OrderPickedUp, OrderDelivered}: {RoleRider},
}

func TestCheckTransitionEveryCombination(t *testing.T) {
	statuses := []OrderStatus{OrderPlaced, OrderAccepted, OrderReady, OrderPickedUp, OrderDelivered, OrderCancelled}
	roles := []Role{RoleCustomer, RoleRestaurant, RoleRider, RoleAdmin}
	for _, from := range statuses {
		for _, to := range statuses {
			allowed, legal := legalMoves[[2]OrderStatus{from, to}]
			for _, role := range roles {
				err := CheckTransition(from, to, role)
				switch {
				case !legal && !errors.Is(err, ErrConflict):
					t.Errorf("%s→%s as %s: want conflict (illegal move), got %v", from, to, role, err)
				case legal && contains(allowed, role) && err != nil:
					t.Errorf("%s→%s as %s: want allowed, got %v", from, to, role, err)
				case legal && !contains(allowed, role) && !errors.Is(err, ErrForbidden):
					t.Errorf("%s→%s as %s: want forbidden (wrong role), got %v", from, to, role, err)
				}
			}
		}
	}
}

func TestFinishedOrdersCannotMove(t *testing.T) {
	for _, from := range []OrderStatus{OrderDelivered, OrderCancelled} {
		for _, to := range []OrderStatus{OrderPlaced, OrderAccepted, OrderReady, OrderPickedUp, OrderDelivered, OrderCancelled} {
			if err := CheckTransition(from, to, RoleAdmin); !errors.Is(err, ErrConflict) {
				t.Errorf("%s→%s should be a conflict, got %v", from, to, err)
			}
		}
	}
}

func TestTotalCents(t *testing.T) {
	got := TotalCents([]OrderItem{{Qty: 2, PriceCents: 1050}, {Qty: 1, PriceCents: 199}})
	if got != 2299 {
		t.Fatalf("got %d, want 2299", got)
	}
}

func TestHasParticipant(t *testing.T) {
	o := Order{CustomerID: "c1", RestaurantID: "s1", RiderID: "r1"}
	tests := []struct {
		p    Principal
		want bool
	}{
		{Principal{"c1", RoleCustomer}, true},
		{Principal{"c2", RoleCustomer}, false},
		{Principal{"s1", RoleRestaurant}, true},
		{Principal{"s2", RoleRestaurant}, false},
		{Principal{"r1", RoleRider}, true},
		{Principal{"r2", RoleRider}, false},
		{Principal{"c1", RoleRider}, false}, // right id, wrong role
		{Principal{"anyone", RoleAdmin}, true},
	}
	for _, tc := range tests {
		if got := o.HasParticipant(tc.p); got != tc.want {
			t.Errorf("%+v: got %v, want %v", tc.p, got, tc.want)
		}
	}
	if (Order{CustomerID: "c1"}).HasParticipant(Principal{"", RoleRider}) {
		t.Error("an unassigned order must not match a rider with an empty id")
	}
}

func contains(roles []Role, r Role) bool {
	for _, x := range roles {
		if x == r {
			return true
		}
	}
	return false
}
