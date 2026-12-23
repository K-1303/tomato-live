package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
)

type fakeOrderRepo struct {
	orders      map[string]domain.Order
	keys        map[string][2]string // "customer|key" → {hash, orderID}
	restaurants map[string]bool
	events      []string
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

func validInput() CreateOrderInput {
	return CreateOrderInput{
		CustomerID: "cust-1", IdempotencyKey: "key-1", RestaurantID: "rest-1", DropLat: 12.9, DropLng: 77.6,
		Items: []domain.OrderItem{{Name: "dosa", Qty: 2, PriceCents: 1050}, {Name: "tea", Qty: 1, PriceCents: 199}},
	}
}

func TestCreateComputesTotalAndStartsPlaced(t *testing.T) {
	repo := newFakeOrderRepo()
	order, created, err := NewOrders(&fakeTx{}, repo).Create(context.Background(), validInput())
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if order.Status != domain.OrderPlaced || order.TotalCents != 2299 || order.CustomerID != "cust-1" {
		t.Fatalf("unexpected order: %+v", order)
	}
}

func TestCreateSameKeySameRequestReturnsOriginal(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo)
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
	uc := NewOrders(&fakeTx{}, newFakeOrderRepo())
	uc.Create(context.Background(), validInput())

	different := validInput()
	different.Items[0].Qty = 3
	if _, _, err := uc.Create(context.Background(), different); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("got %v, want conflict", err)
	}
}

func TestCreateKeysAreScopedPerCustomer(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrders(&fakeTx{}, repo)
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
	if _, _, err := NewOrders(&fakeTx{}, newFakeOrderRepo()).Create(context.Background(), in); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("got %v, want invalid", err)
	}
}

func placedOrder(t *testing.T, repo *fakeOrderRepo) domain.Order {
	t.Helper()
	o, _, err := NewOrders(&fakeTx{}, repo).Create(context.Background(), validInput())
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
	uc := NewOrders(&fakeTx{}, repo)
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
	uc := NewOrders(&fakeTx{}, repo)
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
	uc := NewOrders(&fakeTx{}, repo)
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
	uc := NewOrders(&fakeTx{}, repo)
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
	uc := NewOrders(&fakeTx{}, repo)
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
