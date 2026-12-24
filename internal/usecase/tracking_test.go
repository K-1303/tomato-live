package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type fakeTrackingRepo struct {
	order domain.Order
	err   error
}

func (f *fakeTrackingRepo) GetOrder(context.Context, string) (domain.Order, error) {
	return f.order, f.err
}
func (f *fakeTrackingRepo) RestaurantLocation(context.Context, string) (float64, float64, error) {
	return 12.97, 77.59, nil
}

func trackedOrder() domain.Order {
	return domain.Order{ID: "o1", CustomerID: "cust-1", RestaurantID: "rest-1", Status: domain.OrderAccepted, DropLat: 12.98, DropLng: 77.59}
}

func recv(t *testing.T, ch <-chan domain.TrackUpdate) domain.TrackUpdate {
	t.Helper()
	select {
	case u, ok := <-ch:
		if !ok {
			t.Fatal("stream closed")
		}
		return u
	case <-time.After(2 * time.Second):
		t.Fatal("no update")
	}
	return domain.TrackUpdate{}
}

func TestOnlyTheCustomerOrAnAdminMayTrack(t *testing.T) {
	uc := NewTracking(&fakeTrackingRepo{order: trackedOrder()}, &fakeLocationRepo{}, newFakeEvents())
	tests := []struct {
		name   string
		caller domain.Principal
		want   error
	}{
		{"customer", cust1, nil},
		{"admin", admin, nil},
		{"another customer", domain.Principal{UserID: "cust-2", Role: domain.RoleCustomer}, domain.ErrNotFound},
		{"the restaurant", rest1, domain.ErrNotFound},
		{"a rider", domain.Principal{UserID: "r1", Role: domain.RoleRider}, domain.ErrNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if _, _, err := uc.Subscribe(ctx, tc.caller, "o1"); !errors.Is(err, tc.want) && (tc.want != nil || err != nil) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	missing := NewTracking(&fakeTrackingRepo{err: domain.ErrNotFound}, &fakeLocationRepo{}, newFakeEvents())
	if _, _, err := missing.Subscribe(context.Background(), cust1, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown order: %v", err)
	}
}

func TestSnapshotHasNoETAUntilARiderIsAssignedAndHasAPosition(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	snap, _, err := NewTracking(&fakeTrackingRepo{order: trackedOrder()}, &fakeLocationRepo{}, newFakeEvents()).Subscribe(ctx, cust1, "o1")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Type != "snapshot" || snap.Status != domain.OrderAccepted || snap.RiderID != "" || snap.Rider != nil || snap.ETASeconds != nil {
		t.Fatalf("snapshot %+v", snap)
	}
}

func TestSnapshotOfAnOrderOnTheWayHasPositionAndETA(t *testing.T) {
	o := trackedOrder()
	o.Status, o.RiderID = domain.OrderPickedUp, "rider-1"
	pos := domain.Point{Lat: 12.97, Lng: 77.59} // ~1.1 km from the drop: 1.11 × 1.3 ÷ 25 h ≈ 208 s
	locs := &fakeLocationRepo{positions: map[string]domain.Point{"rider-1": pos}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	snap, _, err := NewTracking(&fakeTrackingRepo{order: o}, locs, newFakeEvents()).Subscribe(ctx, cust1, "o1")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Rider == nil || *snap.Rider != pos || snap.ETASeconds == nil || *snap.ETASeconds < 200 || *snap.ETASeconds > 215 {
		t.Fatalf("snapshot %+v eta=%v", snap, snap.ETASeconds)
	}
}

func TestUpdatesFollowTheOrderFromAssignmentToDelivery(t *testing.T) {
	events := newFakeEvents()
	o := trackedOrder()
	o.Status = domain.OrderReady
	locs := &fakeLocationRepo{positions: map[string]domain.Point{"rider-1": {Lat: 12.971, Lng: 77.59}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, updates, err := NewTracking(&fakeTrackingRepo{order: o}, locs, events).Subscribe(ctx, cust1, "o1")
	if err != nil {
		t.Fatal(err)
	}

	events.feed <- domain.TrackEvent{Type: domain.TrackStatus, Status: domain.OrderReady, RiderID: "rider-1"}
	u := recv(t, updates)
	if u.Type != "status" || u.RiderID != "rider-1" || u.Rider == nil || u.ETASeconds == nil {
		t.Fatalf("assignment: %+v (the rider's stored position should give an ETA at once)", u)
	}
	before := *u.ETASeconds

	events.feed <- domain.TrackEvent{Type: domain.TrackLocation, Lat: 12.9705, Lng: 77.59}
	u = recv(t, updates)
	if u.Type != "location" || u.Rider.Lat != 12.9705 || *u.ETASeconds >= before {
		t.Fatalf("a rider moving toward the restaurant must lower the ETA: %+v (was %d)", u, before)
	}

	events.feed <- domain.TrackEvent{Type: domain.TrackStatus, Status: domain.OrderPickedUp, RiderID: "rider-1"}
	if u = recv(t, updates); u.Status != domain.OrderPickedUp || u.ETASeconds == nil {
		t.Fatalf("picked up: %+v", u)
	}

	events.feed <- domain.TrackEvent{Type: domain.TrackStatus, Status: domain.OrderDelivered, RiderID: "rider-1"}
	if u = recv(t, updates); u.Status != domain.OrderDelivered || u.ETASeconds != nil {
		t.Fatalf("delivered must carry no ETA: %+v", u)
	}
	select {
	case _, ok := <-updates:
		if ok {
			t.Fatal("stream must end after delivery")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream still open after delivery")
	}
}

func TestStreamEndsWhenTheClientLeaves(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	_, updates, err := NewTracking(&fakeTrackingRepo{order: trackedOrder()}, &fakeLocationRepo{}, newFakeEvents()).Subscribe(ctx, cust1, "o1")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, ok := <-updates:
		if ok {
			t.Fatal("unexpected update")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream still open after the client left")
	}
}

func TestAnAlreadyDeliveredOrderGivesASnapshotAndEnds(t *testing.T) {
	o := trackedOrder()
	o.Status = domain.OrderDelivered
	_, updates, err := NewTracking(&fakeTrackingRepo{order: o}, &fakeLocationRepo{}, newFakeEvents()).Subscribe(context.Background(), cust1, "o1")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-updates:
		if ok {
			t.Fatal("unexpected update")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream must be closed")
	}
}
