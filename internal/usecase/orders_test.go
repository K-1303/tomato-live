package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type fakeOrderRepo struct {
	orders      map[string]domain.Order
	keys        map[string][2]string // "customer|key" → {hash, orderID}
	restaurants map[string]bool
	events      []string
	released    []string          // riders whose slot was freed
	pending     map[string]string // orderID → rider with an open offer
}

func newFakeOrderRepo() *fakeOrderRepo {
	return &fakeOrderRepo{
		orders:      map[string]domain.Order{},
		keys:        map[string][2]string{},
		restaurants: map[string]bool{"rest-1": true},
	}
}

func (f *fakeOrderRepo) ReserveIdempotencyKey(_ context.Context, customerID, key, hash, orderID string) (bool, error) {
	k := customerID + "|" + key
	if _, taken := f.keys[k]; taken {
		return false, nil
	}
	f.keys[k] = [2]string{hash, orderID}
	return true, nil
}
func (f *fakeOrderRepo) GetIdempotencyKey(_ context.Context, customerID, key string) (string, string, error) {
	v, ok := f.keys[customerID+"|"+key]
	if !ok {
		return "", "", domain.ErrNotFound
	}
	return v[0], v[1], nil
}
func (f *fakeOrderRepo) RestaurantExists(_ context.Context, id string) (bool, error) {
	return f.restaurants[id], nil
}
func (f *fakeOrderRepo) CreateOrder(_ context.Context, o domain.Order) error {
	f.orders[o.ID] = o
	return nil
}
func (f *fakeOrderRepo) GetOrder(_ context.Context, id string) (domain.Order, error) {
	o, ok := f.orders[id]
	if !ok {
		return domain.Order{}, domain.ErrNotFound
	}
	return o, nil
}
func (f *fakeOrderRepo) LockOrder(ctx context.Context, id string) (domain.Order, error) {
	return f.GetOrder(ctx, id)
}
func (f *fakeOrderRepo) SetOrderStatus(_ context.Context, id string, s domain.OrderStatus) error {
	o := f.orders[id]
	o.Status = s
	f.orders[id] = o
	return nil
}
func (f *fakeOrderRepo) AddOrderEvent(_ context.Context, _ string, from, to domain.OrderStatus, _ string) error {
	f.events = append(f.events, string(from)+">"+string(to))
	return nil
}

func (f *fakeOrderRepo) ReleaseRiderSlot(_ context.Context, riderID string) error {
	f.released = append(f.released, riderID)
	return nil
}
func (f *fakeOrderRepo) CancelPendingOffer(_ context.Context, orderID string) (string, error) {
	rider := f.pending[orderID]
	delete(f.pending, orderID)
	return rider, nil
}

type fakeQueue struct {
	offers []string
	err    error
}

func (q *fakeQueue) EnqueueOffer(_ context.Context, orderID string) error {
	q.offers = append(q.offers, orderID)
	return q.err
}
func (q *fakeQueue) EnqueueExpire(context.Context, string, time.Duration) error { return nil }

func validInput() CreateOrderInput {
	return CreateOrderInput{
		CustomerID: "cust-1", IdempotencyKey: "key-1", RestaurantID: "rest-1", DropLat: 12.9, DropLng: 77.6,
		Items: []domain.OrderItem{{Name: "dosa", Qty: 2, PriceCents: 1050}, {Name: "tea", Qty: 1, PriceCents: 199}},
	}
}

func TestCreateComputesTotalAndStartsPlaced(t *testing.T) {
	repo := newFakeOrderRepo()
	order, created, err := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{}).Create(context.Background(), validInput())
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if order.Status != domain.OrderPlaced || order.TotalCents != 2299 || order.CustomerID != "cust-1" {
		t.Fatalf("unexpected order: %+v", order)
	}
}

func TestCreateSameKeySameRequestReturnsOriginal(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	first, _, _ := uc.Create(context.Background(), validInput())

	second, created, err := uc.Create(context.Background(), validInput())
	if err != nil || created {
		t.Fatalf("replay: created=%v err=%v", created, err)
	}
	if second.ID != first.ID || len(repo.orders) != 1 {
		t.Fatalf("replay must return the original order: %s vs %s, %d orders stored", second.ID, first.ID, len(repo.orders))
	}
}

func TestCreateSameKeyDifferentRequestIsConflict(t *testing.T) {
	uc := NewOrders(&fakeTx{}, newFakeOrderRepo(), &fakeQueue{}, &fakeEvents{})
	uc.Create(context.Background(), validInput())

	different := validInput()
	different.Items[0].Qty = 3
	if _, _, err := uc.Create(context.Background(), different); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("got %v, want conflict", err)
	}
}

func TestCreateKeysAreScopedPerCustomer(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	uc.Create(context.Background(), validInput())

	other := validInput()
	other.CustomerID = "cust-2"
	if _, created, err := uc.Create(context.Background(), other); err != nil || !created {
		t.Fatalf("another customer reusing a key must get their own order: created=%v err=%v", created, err)
	}
	if len(repo.orders) != 2 {
		t.Fatalf("got %d orders, want 2", len(repo.orders))
	}
}

func TestCreateRejectsUnknownRestaurant(t *testing.T) {
	in := validInput()
	in.RestaurantID = "nope"
	if _, _, err := NewOrders(&fakeTx{}, newFakeOrderRepo(), &fakeQueue{}, &fakeEvents{}).Create(context.Background(), in); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("got %v, want invalid", err)
	}
}

func placedOrder(t *testing.T, repo *fakeOrderRepo) domain.Order {
	t.Helper()
	o, _, err := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{}).Create(context.Background(), validInput())
	if err != nil {
		t.Fatal(err)
	}
	return o
}

var (
	cust1 = domain.Principal{UserID: "cust-1", Role: domain.RoleCustomer}
	rest1 = domain.Principal{UserID: "rest-1", Role: domain.RoleRestaurant}
	admin = domain.Principal{UserID: "admin-1", Role: domain.RoleAdmin}
)

func TestUpdateStatusWalksTheHappyPathAndRecordsEvents(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	o := placedOrder(t, repo)
	markPaid(repo, o.ID)
	for _, to := range []domain.OrderStatus{domain.OrderAccepted, domain.OrderReady} {
		updated, err := uc.UpdateStatus(context.Background(), rest1, o.ID, to)
		if err != nil || updated.Status != to {
			t.Fatalf("→%s: %+v, %v", to, updated, err)
		}
	}
	if len(repo.events) != 2 || repo.events[0] != "PLACED>ACCEPTED" || repo.events[1] != "ACCEPTED>READY" {
		t.Fatalf("events: %v", repo.events)
	}
}

func TestUpdateStatusRejections(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	o := placedOrder(t, repo)
	stranger := domain.Principal{UserID: "rest-9", Role: domain.RoleRestaurant}

	tests := []struct {
		name   string
		caller domain.Principal
		id     string
		to     domain.OrderStatus
		want   error
	}{
		{"illegal jump", rest1, o.ID, domain.OrderReady, domain.ErrConflict},
		{"wrong role for a legal move", cust1, o.ID, domain.OrderAccepted, domain.ErrForbidden},
		{"someone else's restaurant", stranger, o.ID, domain.OrderAccepted, domain.ErrNotFound},
		{"unknown order", admin, "missing", domain.OrderCancelled, domain.ErrNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := uc.UpdateStatus(context.Background(), tc.caller, tc.id, tc.to); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	if repo.orders[o.ID].Status != domain.OrderPlaced || len(repo.events) != 0 {
		t.Fatalf("rejected requests must change nothing: %+v, events %v", repo.orders[o.ID], repo.events)
	}
}

func markPaid(repo *fakeOrderRepo, id string) {
	o := repo.orders[id]
	o.Paid = true
	repo.orders[id] = o
}

func TestAcceptingNeedsPayment(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	o := placedOrder(t, repo)

	if _, err := uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderAccepted); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("unpaid accept: got %v, want conflict", err)
	}
	// Role and legality are checked before payment, so a customer still gets 403.
	if _, err := uc.UpdateStatus(context.Background(), cust1, o.ID, domain.OrderAccepted); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer accept: got %v, want forbidden", err)
	}
	// Cancelling needs no payment.
	if _, err := uc.UpdateStatus(context.Background(), cust1, o.ID, domain.OrderCancelled); err != nil {
		t.Fatalf("cancel unpaid: %v", err)
	}
	if len(repo.events) != 1 {
		t.Fatalf("only the cancel should be recorded, got %v", repo.events)
	}
}

func TestCancelledOrderStaysCancelled(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	o := placedOrder(t, repo)
	if _, err := uc.UpdateStatus(context.Background(), cust1, o.ID, domain.OrderCancelled); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderAccepted); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("got %v, want conflict", err)
	}
}

func TestGetOnlyShowsOrderToParticipants(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{})
	o := placedOrder(t, repo)

	for _, p := range []domain.Principal{cust1, rest1, admin} {
		if got, err := uc.Get(context.Background(), p, o.ID); err != nil || got.ID != o.ID {
			t.Errorf("%s should see the order: %v", p.Role, err)
		}
	}
	for _, p := range []domain.Principal{
		{UserID: "cust-2", Role: domain.RoleCustomer},
		{UserID: "rider-1", Role: domain.RoleRider},
	} {
		if _, err := uc.Get(context.Background(), p, o.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s %s should get not found, got %v", p.Role, p.UserID, err)
		}
	}
	if _, err := uc.Get(context.Background(), admin, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing order: got %v", err)
	}
}

func TestReadyQueuesDispatchOnceAndOnlyForReady(t *testing.T) {
	repo, queue := newFakeOrderRepo(), &fakeQueue{}
	uc := NewOrders(&fakeTx{}, repo, queue, &fakeEvents{})
	o := placedOrder(t, repo)
	markPaid(repo, o.ID)

	if _, err := uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderAccepted); err != nil {
		t.Fatal(err)
	}
	if len(queue.offers) != 0 {
		t.Fatalf("ACCEPTED must not dispatch: %v", queue.offers)
	}
	if _, err := uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderReady); err != nil {
		t.Fatal(err)
	}
	if len(queue.offers) != 1 || queue.offers[0] != o.ID {
		t.Fatalf("READY must queue one dispatch job: %v", queue.offers)
	}
}

func TestQueueFailureDoesNotFailTheStatusChange(t *testing.T) {
	repo, queue := newFakeOrderRepo(), &fakeQueue{err: errors.New("redis down")}
	uc := NewOrders(&fakeTx{}, repo, queue, &fakeEvents{})
	o := placedOrder(t, repo)
	markPaid(repo, o.ID)
	uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderAccepted)

	got, err := uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderReady)
	if err != nil || got.Status != domain.OrderReady {
		t.Fatalf("status change must stand: %+v, %v", got, err)
	}
}

func TestEndingAnOrderFreesTheRidersSlot(t *testing.T) {
	rider := domain.Principal{UserID: "rider-1", Role: domain.RoleRider}
	tests := []struct {
		name    string
		from    domain.OrderStatus
		caller  domain.Principal
		to      domain.OrderStatus
		riderID string
		pending string
		want    []string
	}{
		{"delivered", domain.OrderPickedUp, rider, domain.OrderDelivered, "rider-1", "", []string{"rider-1"}},
		{"cancelled after assignment", domain.OrderReady, admin, domain.OrderCancelled, "rider-1", "", []string{"rider-1"}},
		{"cancelled while an offer is open", domain.OrderReady, admin, domain.OrderCancelled, "", "rider-2", []string{"rider-2"}},
		{"cancelled with no rider or offer", domain.OrderPlaced, cust1, domain.OrderCancelled, "", "", nil},
		{"picked up keeps the slot", domain.OrderReady, rider, domain.OrderPickedUp, "rider-1", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeOrderRepo()
			o := placedOrder(t, repo)
			stored := repo.orders[o.ID]
			stored.Status, stored.RiderID = tc.from, tc.riderID
			repo.orders[o.ID] = stored
			repo.pending = map[string]string{}
			if tc.pending != "" {
				repo.pending[o.ID] = tc.pending
			}
			if _, err := NewOrders(&fakeTx{}, repo, &fakeQueue{}, &fakeEvents{}).UpdateStatus(context.Background(), tc.caller, o.ID, tc.to); err != nil {
				t.Fatal(err)
			}
			if len(repo.released) != len(tc.want) || (len(tc.want) == 1 && repo.released[0] != tc.want[0]) {
				t.Fatalf("released %v, want %v", repo.released, tc.want)
			}
		})
	}
}

type fakeEvents struct {
	published map[string][]domain.TrackEvent
	tracked   map[string]map[string]bool // rider → orders
	feed      chan domain.TrackEvent     // Subscribe returns this
}

func newFakeEvents() *fakeEvents {
	return &fakeEvents{published: map[string][]domain.TrackEvent{}, tracked: map[string]map[string]bool{}, feed: make(chan domain.TrackEvent, 16)}
}

func (f *fakeEvents) Publish(_ context.Context, orderID string, ev domain.TrackEvent) error {
	if f.published == nil {
		f.published = map[string][]domain.TrackEvent{}
	}
	f.published[orderID] = append(f.published[orderID], ev)
	return nil
}
func (f *fakeEvents) Subscribe(context.Context, string) (<-chan domain.TrackEvent, error) {
	return f.feed, nil
}
func (f *fakeEvents) TrackRider(_ context.Context, riderID, orderID string) error {
	if f.tracked == nil {
		f.tracked = map[string]map[string]bool{}
	}
	if f.tracked[riderID] == nil {
		f.tracked[riderID] = map[string]bool{}
	}
	f.tracked[riderID][orderID] = true
	return nil
}
func (f *fakeEvents) UntrackRider(_ context.Context, riderID, orderID string) error {
	delete(f.tracked[riderID], orderID)
	return nil
}
func (f *fakeEvents) RiderOrders(_ context.Context, riderID string) ([]string, error) {
	var ids []string
	for id := range f.tracked[riderID] {
		ids = append(ids, id)
	}
	return ids, nil
}

func TestStatusChangesArePublishedAfterTheyStick(t *testing.T) {
	repo, events := newFakeOrderRepo(), newFakeEvents()
	uc := NewOrders(&fakeTx{}, repo, &fakeQueue{}, events)
	o := placedOrder(t, repo)
	markPaid(repo, o.ID)

	if _, err := uc.UpdateStatus(context.Background(), rest1, o.ID, domain.OrderAccepted); err != nil {
		t.Fatal(err)
	}
	if got := events.published[o.ID]; len(got) != 1 || got[0].Type != domain.TrackStatus || got[0].Status != domain.OrderAccepted {
		t.Fatalf("published %+v", got)
	}
	// A rejected change publishes nothing.
	if _, err := uc.UpdateStatus(context.Background(), cust1, o.ID, domain.OrderReady); err == nil {
		t.Fatal("expected rejection")
	}
	if len(events.published[o.ID]) != 1 {
		t.Fatalf("a rejected change must not publish: %+v", events.published[o.ID])
	}
}

func TestEndingAnOrderStopsLocationUpdatesForIt(t *testing.T) {
	repo, events := newFakeOrderRepo(), newFakeEvents()
	o := placedOrder(t, repo)
	stored := repo.orders[o.ID]
	stored.Status, stored.RiderID = domain.OrderPickedUp, "rider-1"
	repo.orders[o.ID] = stored
	events.TrackRider(context.Background(), "rider-1", o.ID)

	rider := domain.Principal{UserID: "rider-1", Role: domain.RoleRider}
	if _, err := NewOrders(&fakeTx{}, repo, &fakeQueue{}, events).UpdateStatus(context.Background(), rider, o.ID, domain.OrderDelivered); err != nil {
		t.Fatal(err)
	}
	if ids, _ := events.RiderOrders(context.Background(), "rider-1"); len(ids) != 0 {
		t.Fatalf("still tracking %v", ids)
	}
	if last := events.published[o.ID]; len(last) != 1 || last[0].RiderID != "rider-1" || last[0].Status != domain.OrderDelivered {
		t.Fatalf("published %+v", last)
	}
}
