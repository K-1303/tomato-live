package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

func nextUpdate(t *testing.T, ch <-chan domain.TrackUpdate) domain.TrackUpdate {
	t.Helper()
	select {
	case u, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return u
	case <-time.After(3 * time.Second):
		t.Fatal("no update")
	}
	return domain.TrackUpdate{}
}

// The whole journey as the customer sees it, on real Postgres and Redis.
func TestCustomerWatchesAnOrderFromReadyToDelivered(t *testing.T) {
	w := newDispatchWorld(t, 1, 2)
	rider := w.riders[0]
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()

	// An order that is paid and accepted but not ready yet.
	o := w.readyOrderUntil(t, domain.OrderAccepted)
	customer := w.principal(w.customer)

	snap, updates, err := w.tracking.Subscribe(ctx, customer, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status != domain.OrderAccepted || snap.RiderID != "" || snap.ETASeconds != nil {
		t.Fatalf("snapshot %+v", snap)
	}

	if _, err := w.orders.UpdateStatus(w.ctx, w.principal(w.restaurant), o.ID, domain.OrderReady); err != nil {
		t.Fatal(err)
	}
	if u := nextUpdate(t, updates); u.Type != "status" || u.Status != domain.OrderReady || u.RiderID != "" || u.ETASeconds != nil {
		t.Fatalf("ready: %+v", u)
	}

	// Dispatch assigns the rider: the customer is told, and the ETA appears at once
	// because the rider's last ping is already known.
	if err := w.dispatch.OfferToNextRider(w.ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	offerID, _ := w.offerFor(t, o.ID, "PENDING")
	if _, err := w.dispatch.Accept(w.ctx, w.principal(rider), rider.ID, offerID); err != nil {
		t.Fatal(err)
	}
	u := nextUpdate(t, updates)
	if u.Type != "status" || u.RiderID != rider.ID || u.Rider == nil || u.ETASeconds == nil {
		t.Fatalf("assigned: %+v", u)
	}
	far := *u.ETASeconds

	// The rider rides toward the restaurant: each ping reaches the customer with a lower ETA.
	if err := w.locations.Ping(w.ctx, w.principal(rider), rider.ID, restLat+0.0001, restLng); err != nil {
		t.Fatal(err)
	}
	u = nextUpdate(t, updates)
	if u.Type != "location" || u.Rider.Lat != restLat+0.0001 || *u.ETASeconds >= far {
		t.Fatalf("location: %+v (ETA was %d)", u, far)
	}

	for _, to := range []domain.OrderStatus{domain.OrderPickedUp, domain.OrderDelivered} {
		if _, err := w.orders.UpdateStatus(w.ctx, w.principal(rider), o.ID, to); err != nil {
			t.Fatal(err)
		}
		if u = nextUpdate(t, updates); u.Status != to {
			t.Fatalf("→%s: %+v", to, u)
		}
	}
	if u.ETASeconds != nil {
		t.Fatalf("delivered must carry no ETA: %+v", u)
	}
	select {
	case _, ok := <-updates:
		if ok {
			t.Fatal("stream must end after delivery")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream still open after delivery")
	}

	// After delivery the rider's pings no longer go to this order.
	if ids, _ := w.events.RiderOrders(w.ctx, rider.ID); len(ids) != 0 {
		t.Fatalf("rider still tracked for %v after delivery", ids)
	}
	late, lateUpdates, _ := w.tracking.Subscribe(ctx, customer, o.ID)
	if late.Status != domain.OrderDelivered {
		t.Fatalf("late subscriber sees %+v", late)
	}
	select {
	case _, ok := <-lateUpdates:
		if ok {
			t.Fatal("unexpected update")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a delivered order's stream must be closed")
	}
}

func TestPingsOnlyReachTheOrdersTheRiderCarries(t *testing.T) {
	w := newDispatchWorld(t, 2, 1)
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	mine, theirs := w.readyOrder(t), w.readyOrder(t)
	for i, o := range []domain.Order{mine, theirs} {
		w.dispatch.OfferToNextRider(w.ctx, o.ID)
		offerID, riderID := w.offerFor(t, o.ID, "PENDING")
		if riderID != w.riders[i].ID {
			t.Fatalf("order %d went to %s", i, riderID)
		}
		if _, err := w.dispatch.Accept(w.ctx, w.principal(w.riders[i]), riderID, offerID); err != nil {
			t.Fatal(err)
		}
	}
	_, mineUpdates, _ := w.tracking.Subscribe(ctx, w.principal(w.customer), mine.ID)
	_, theirUpdates, _ := w.tracking.Subscribe(ctx, w.principal(w.customer), theirs.ID)

	w.locations.Ping(w.ctx, w.principal(w.riders[0]), w.riders[0].ID, restLat+0.002, restLng)
	if u := nextUpdate(t, mineUpdates); u.Type != "location" {
		t.Fatalf("got %+v", u)
	}
	select {
	case u := <-theirUpdates:
		t.Fatalf("another rider's order got %+v", u)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestCancellingAnAssignedOrderEndsItsStreamAndStopsTheLocationFeed(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	rider := w.riders[0]
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, _ := w.offerFor(t, o.ID, "PENDING")
	if _, err := w.dispatch.Accept(w.ctx, w.principal(rider), rider.ID, offerID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	_, updates, err := w.tracking.Subscribe(ctx, w.principal(w.customer), o.ID)
	if err != nil {
		t.Fatal(err)
	}

	admin := domain.Principal{UserID: "00000000-0000-4000-8000-000000000001", Role: domain.RoleAdmin}
	if _, err := w.orders.UpdateStatus(w.ctx, admin, o.ID, domain.OrderCancelled); err != nil {
		t.Fatal(err)
	}
	if u := nextUpdate(t, updates); u.Status != domain.OrderCancelled {
		t.Fatalf("got %+v", u)
	}
	select {
	case _, ok := <-updates:
		if ok {
			t.Fatal("unexpected update")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream must end after cancel")
	}
}

func TestTrackingIsPrivateToTheOrdersCustomer(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	o := w.readyOrder(t)
	for _, p := range []domain.Principal{w.principal(w.restaurant), w.principal(w.riders[0]), {UserID: "00000000-0000-4000-8000-0000000000aa", Role: domain.RoleCustomer}} {
		if _, _, err := w.tracking.Subscribe(w.ctx, p, o.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: got %v, want not found", p.Role, err)
		}
	}
}
