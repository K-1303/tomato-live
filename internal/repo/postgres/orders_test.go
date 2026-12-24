package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/repo/postgres"
	"github.com/tomato-live/backend/internal/testdb"
	"github.com/tomato-live/backend/internal/usecase"
)

type world struct {
	ctx        context.Context
	pool       *pgxpool.Pool
	orders     *usecase.Orders
	payments   *usecase.Payments
	auth       *usecase.Auth
	customers  []usecase.CreatedActor
	restaurant usecase.CreatedActor
	rider      usecase.CreatedActor
}

func newWorld(t *testing.T, customers int) world {
	t.Helper()
	pool := testdb.New(t)
	store := postgres.NewStore(pool)
	ctx := context.Background()
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	actors, err := usecase.NewActors(store, store, auth).Create(ctx,
		usecase.CreateActorsInput{Riders: 1, Restaurants: 1, Customers: customers, Lat: 12.9, Lng: 77.6, RiderCapacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	return world{
		ctx: ctx, pool: pool, auth: auth,
		orders:   usecase.NewOrders(store, store, noQueue{}, noEvents{}),
		payments: usecase.NewPayments(store, store, []byte(webhookSecret)),
		rider:    actors[0], restaurant: actors[1], customers: actors[2:],
	}
}

func (w world) input(customer int, key string, qty int) usecase.CreateOrderInput {
	return usecase.CreateOrderInput{
		CustomerID: w.customers[customer].ID, IdempotencyKey: key, RestaurantID: w.restaurant.ID,
		Items:   []domain.OrderItem{{Name: "dosa", Qty: qty, PriceCents: 1050}},
		DropLat: 12.95, DropLng: 77.65,
	}
}

func (w world) principal(a usecase.CreatedActor) domain.Principal {
	return domain.Principal{UserID: a.ID, Role: a.Role}
}

func (w world) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestParallelCreatesWithSameKeyMakeOneOrder(t *testing.T) {
	w := newWorld(t, 1)
	const parallel = 25
	type result struct {
		id      string
		created bool
		err     error
	}
	results := make([]result, parallel)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			o, created, err := w.orders.Create(w.ctx, w.input(0, "same-key", 2))
			results[i] = result{o.ID, created, err}
		}()
	}
	close(start)
	wg.Wait()

	createdCount := 0
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("unexpected error: %v", r.err)
		}
		if r.created {
			createdCount++
		}
		if r.id != results[0].id {
			t.Fatalf("callers got different orders: %s vs %s", r.id, results[0].id)
		}
	}
	if createdCount != 1 || w.count(t, "orders") != 1 || w.count(t, "idempotency_keys") != 1 {
		t.Fatalf("created=%d orders=%d keys=%d, want 1 of each", createdCount, w.count(t, "orders"), w.count(t, "idempotency_keys"))
	}
}

func TestParallelCreatesWithSameKeyButDifferentBodiesOnlyOneWins(t *testing.T) {
	w := newWorld(t, 1)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids, conflicts := map[string]bool{}, 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, _, err := w.orders.Create(w.ctx, w.input(0, "k", 1+i%2)) // two different bodies
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, domain.ErrConflict) {
				conflicts++
			} else if err != nil {
				t.Errorf("unexpected error: %v", err)
			} else {
				ids[o.ID] = true
			}
		}()
	}
	wg.Wait()
	if len(ids) != 1 || w.count(t, "orders") != 1 || conflicts == 0 {
		t.Fatalf("distinct orders=%d stored=%d conflicts=%d", len(ids), w.count(t, "orders"), conflicts)
	}
}

func TestSameKeyFromDifferentCustomersMakesSeparateOrders(t *testing.T) {
	w := newWorld(t, 2)
	a, _, errA := w.orders.Create(w.ctx, w.input(0, "k", 1))
	b, _, errB := w.orders.Create(w.ctx, w.input(1, "k", 1))
	if errA != nil || errB != nil || a.ID == b.ID {
		t.Fatalf("a=%s b=%s errs=%v %v", a.ID, b.ID, errA, errB)
	}
}

func TestFailedCreateLeavesNothingBehind(t *testing.T) {
	w := newWorld(t, 1)
	in := w.input(0, "k", 1)
	in.RestaurantID = "33333333-3333-4333-8333-333333333333" // no such restaurant
	if _, _, err := w.orders.Create(w.ctx, in); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("got %v, want invalid", err)
	}
	if w.count(t, "orders") != 0 || w.count(t, "idempotency_keys") != 0 {
		t.Fatal("a failed create must not leave an order or a claimed key")
	}
	if _, created, err := w.orders.Create(w.ctx, w.input(0, "k", 1)); err != nil || !created {
		t.Fatalf("retry: created=%v err=%v", created, err)
	}
}

func TestOrderLifecycleThroughTheDatabase(t *testing.T) {
	w := newWorld(t, 1)
	customer, restaurant, rider := w.principal(w.customers[0]), w.principal(w.restaurant), w.principal(w.rider)
	order, _, err := w.orders.Create(w.ctx, w.input(0, "k", 2))
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != domain.OrderPlaced || order.TotalCents != 2100 || order.Paid || len(order.Items) != 1 || order.Items[0].PriceCents != 1050 {
		t.Fatalf("unexpected new order: %+v", order)
	}

	// not visible to the rider until assigned
	if _, err := w.orders.Get(w.ctx, rider, order.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unassigned rider: got %v", err)
	}
	w.pay(t, order, "evt-lifecycle")
	for _, step := range []struct {
		who domain.Principal
		to  domain.OrderStatus
	}{{restaurant, domain.OrderAccepted}, {restaurant, domain.OrderReady}} {
		if _, err := w.orders.UpdateStatus(w.ctx, step.who, order.ID, step.to); err != nil {
			t.Fatalf("→%s: %v", step.to, err)
		}
	}
	// Dispatch has its own tests; assign by hand, holding a slot as dispatch does.
	if _, err := w.pool.Exec(w.ctx, `UPDATE orders SET rider_id = $1 WHERE id = $2`, w.rider.ID, order.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx, `UPDATE riders SET load = 1 WHERE user_id = $1`, w.rider.ID); err != nil {
		t.Fatal(err)
	}
	for _, to := range []domain.OrderStatus{domain.OrderPickedUp, domain.OrderDelivered} {
		if _, err := w.orders.UpdateStatus(w.ctx, rider, order.ID, to); err != nil {
			t.Fatalf("→%s: %v", to, err)
		}
	}
	final, err := w.orders.Get(w.ctx, customer, order.ID)
	if err != nil || final.Status != domain.OrderDelivered || final.RiderID != w.rider.ID {
		t.Fatalf("final order: %+v, %v", final, err)
	}
	if w.count(t, "order_events") != 4 {
		t.Fatalf("got %d events, want 4", w.count(t, "order_events"))
	}
	if _, err := w.orders.UpdateStatus(w.ctx, customer, order.ID, domain.OrderCancelled); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("cancel after delivery: got %v, want conflict", err)
	}
}

// Accept racing cancel: exactly one wins and the final status matches. Repeated to give the race room to show.
func TestRacingAcceptAndCancelHaveExactlyOneWinner(t *testing.T) {
	w := newWorld(t, 1)
	customer, restaurant := w.principal(w.customers[0]), w.principal(w.restaurant)
	for round := 0; round < 40; round++ {
		order, _, err := w.orders.Create(w.ctx, w.input(0, "round-"+string(rune('a'+round%26))+string(rune('a'+round/26)), 1))
		if err != nil {
			t.Fatal(err)
		}
		w.pay(t, order, fmt.Sprintf("evt-round-%d", round))
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, move := range []struct {
			who domain.Principal
			to  domain.OrderStatus
		}{{restaurant, domain.OrderAccepted}, {customer, domain.OrderCancelled}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = w.orders.UpdateStatus(w.ctx, move.who, order.ID, move.to)
			}()
		}
		close(start)
		wg.Wait()

		wins := 0
		for _, e := range errs {
			if e == nil {
				wins++
			}
		}
		final, _ := w.orders.Get(w.ctx, customer, order.ID)
		switch {
		case wins != 1:
			t.Fatalf("round %d: %d winners (errors: %v)", round, wins, errs)
		case errs[0] == nil && final.Status != domain.OrderAccepted, errs[1] == nil && final.Status != domain.OrderCancelled:
			t.Fatalf("round %d: final status %s does not match the winner (errors: %v)", round, final.Status, errs)
		}
	}
	if w.count(t, "order_events") != 40 {
		t.Fatalf("got %d events, want one per order (40)", w.count(t, "order_events"))
	}
}

// noQueue drops jobs: these tests do not run the worker.
type noQueue struct{}

func (noQueue) EnqueueOffer(context.Context, string) error                 { return nil }
func (noQueue) EnqueueExpire(context.Context, string, time.Duration) error { return nil }

// noEvents drops live updates: these tests do not watch orders.
type noEvents struct{}

func (noEvents) Publish(context.Context, string, domain.TrackEvent) error { return nil }
func (noEvents) Subscribe(context.Context, string) (<-chan domain.TrackEvent, error) {
	return nil, nil
}
func (noEvents) TrackRider(context.Context, string, string) error      { return nil }
func (noEvents) UntrackRider(context.Context, string, string) error    { return nil }
func (noEvents) RiderOrders(context.Context, string) ([]string, error) { return nil, nil }
