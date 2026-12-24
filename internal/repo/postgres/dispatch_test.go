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
	redisrepo "github.com/tomato-live/backend/internal/repo/redis"
	"github.com/tomato-live/backend/internal/testdb"
	"github.com/tomato-live/backend/internal/testredis"
	"github.com/tomato-live/backend/internal/usecase"
)

const (
	restLat, restLng = 12.9, 77.6
	eps              = 1e-9
)

// recordingQueue stands in for Asynq: the tests call the usecase the way the worker would.
type recordingQueue struct {
	mu      sync.Mutex
	offers  []string
	expires []string
}

func (q *recordingQueue) EnqueueOffer(_ context.Context, orderID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.offers = append(q.offers, orderID)
	return nil
}

func (q *recordingQueue) EnqueueExpire(_ context.Context, offerID string, _ time.Duration) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.expires = append(q.expires, offerID)
	return nil
}

func (q *recordingQueue) offerJobs() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.offers)
}

type dispatchWorld struct {
	ctx        context.Context
	pool       *pgxpool.Pool
	orders     *usecase.Orders
	payments   *usecase.Payments
	dispatch   *usecase.Dispatch
	tracking   *usecase.Tracking
	events     *redisrepo.Events
	locations  *usecase.Locations
	queue      *recordingQueue
	riders     []usecase.CreatedActor // riders[0] is the closest to the restaurant
	restaurant usecase.CreatedActor
	customer   usecase.CreatedActor
	seq        int
}

// newDispatchWorld creates riders all online within a few hundred metres of the restaurant.
func newDispatchWorld(t *testing.T, riders, capacity int) *dispatchWorld {
	t.Helper()
	pool := testdb.New(t)
	rdb, prefix := testredis.New(t)
	store := postgres.NewStore(pool)
	locRepo := redisrepo.NewLocations(rdb, prefix)
	queue := &recordingQueue{}
	events := redisrepo.NewEvents(rdb, prefix)
	ctx := context.Background()
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	actors, err := usecase.NewActors(store, store, auth).Create(ctx,
		usecase.CreateActorsInput{Riders: riders, Restaurants: 1, Customers: 1, Lat: restLat, Lng: restLng, RiderCapacity: capacity})
	if err != nil {
		t.Fatal(err)
	}
	w := &dispatchWorld{
		ctx: ctx, pool: pool, queue: queue,
		orders:     usecase.NewOrders(store, store, queue, events),
		payments:   usecase.NewPayments(store, store, []byte(webhookSecret)),
		dispatch:   usecase.NewDispatch(store, store, locRepo, queue, events),
		events:     events,
		tracking:   usecase.NewTracking(store, locRepo, events),
		locations:  usecase.NewLocations(locRepo, events),
		riders:     actors[:riders],
		restaurant: actors[riders],
		customer:   actors[riders+1],
	}
	for i, r := range w.riders {
		if err := w.locations.Ping(ctx, w.principal(r), r.ID, restLat+0.001*float64(i+1), restLng); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *dispatchWorld) principal(a usecase.CreatedActor) domain.Principal {
	return domain.Principal{UserID: a.ID, Role: a.Role}
}

// readyOrder takes a new order through payment and the restaurant to READY.
func (w *dispatchWorld) readyOrder(t *testing.T) domain.Order {
	t.Helper()
	return w.readyOrderUntil(t, domain.OrderReady)
}

// readyOrderUntil does the same but stops at ACCEPTED or READY.
func (w *dispatchWorld) readyOrderUntil(t *testing.T, last domain.OrderStatus) domain.Order {
	t.Helper()
	w.seq++
	o, _, err := w.orders.Create(w.ctx, usecase.CreateOrderInput{
		CustomerID: w.customer.ID, IdempotencyKey: fmt.Sprintf("k-%d", w.seq), RestaurantID: w.restaurant.ID,
		Items: []domain.OrderItem{{Name: "dosa", Qty: 1, PriceCents: 1000}}, DropLat: 12.95, DropLng: 77.65,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := eventJSON(fmt.Sprintf("evt-%d", w.seq), o, amount(o.TotalCents))
	if err := w.payments.HandleWebhook(w.ctx, []byte(body), signHeader(webhookSecret, time.Now(), body)); err != nil {
		t.Fatal(err)
	}
	for _, to := range []domain.OrderStatus{domain.OrderAccepted, domain.OrderReady} {
		if o, err = w.orders.UpdateStatus(w.ctx, w.principal(w.restaurant), o.ID, to); err != nil {
			t.Fatal(err)
		}
		if to == last {
			break
		}
	}
	return o
}

func (w *dispatchWorld) offerFor(t *testing.T, orderID, status string) (id, riderID string) {
	t.Helper()
	err := w.pool.QueryRow(w.ctx, `SELECT id::text, rider_id::text FROM offers WHERE order_id = $1 AND status = $2`, orderID, status).Scan(&id, &riderID)
	if err != nil {
		t.Fatalf("no %s offer for order %s: %v", status, orderID, err)
	}
	return id, riderID
}

func (w *dispatchWorld) load(t *testing.T, riderID string) int {
	t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx, `SELECT load FROM riders WHERE user_id = $1`, riderID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (w *dispatchWorld) expireNow(t *testing.T, offerID string) {
	t.Helper()
	if _, err := w.pool.Exec(w.ctx, `UPDATE offers SET expires_at = now() - interval '1 second' WHERE id = $1`, offerID); err != nil {
		t.Fatal(err)
	}
}

func (w *dispatchWorld) assigned(t *testing.T, orderID string) string {
	t.Helper()
	var rider *string
	if err := w.pool.QueryRow(w.ctx, `SELECT rider_id::text FROM orders WHERE id = $1`, orderID).Scan(&rider); err != nil {
		t.Fatal(err)
	}
	if rider == nil {
		return ""
	}
	return *rider
}

func TestOfferGoesToTheNearestRiderAndIsIdempotent(t *testing.T) {
	w := newDispatchWorld(t, 3, 2)
	o := w.readyOrder(t)

	if w.queue.offerJobs() != 1 {
		t.Fatalf("READY must queue one dispatch job, got %d", w.queue.offerJobs())
	}
	for i := 0; i < 3; i++ { // a retried or duplicated job must not offer again
		if err := w.dispatch.OfferToNextRider(w.ctx, o.ID); err != nil {
			t.Fatal(err)
		}
	}
	_, rider := w.offerFor(t, o.ID, "PENDING")
	if rider != w.riders[0].ID {
		t.Fatalf("offered to %s, want the nearest rider %s", rider, w.riders[0].ID)
	}
	var offers int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers`).Scan(&offers)
	if offers != 1 || w.load(t, w.riders[0].ID) != 1 || len(w.queue.expires) != 1 {
		t.Fatalf("offers=%d load=%d expiry jobs=%d, want 1 each", offers, w.load(t, w.riders[0].ID), len(w.queue.expires))
	}
}

func TestParallelDispatchOfOneOrderMakesOneOffer(t *testing.T) {
	w := newDispatchWorld(t, 5, 2)
	o := w.readyOrder(t)

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, 30)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = w.dispatch.OfferToNextRider(w.ctx, o.ID)
		}()
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var offers, reserved int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers WHERE order_id = $1`, o.ID).Scan(&offers)
	w.pool.QueryRow(w.ctx, `SELECT coalesce(sum(load), 0) FROM riders`).Scan(&reserved)
	if offers != 1 || reserved != 1 {
		t.Fatalf("offers=%d reserved slots=%d, want 1 and 1", offers, reserved)
	}
}

func TestFullRiderIsSkipped(t *testing.T) {
	w := newDispatchWorld(t, 2, 1)
	first, second := w.readyOrder(t), w.readyOrder(t)
	for _, o := range []domain.Order{first, second} {
		if err := w.dispatch.OfferToNextRider(w.ctx, o.ID); err != nil {
			t.Fatal(err)
		}
	}
	_, r1 := w.offerFor(t, first.ID, "PENDING")
	_, r2 := w.offerFor(t, second.ID, "PENDING")
	if r1 != w.riders[0].ID || r2 != w.riders[1].ID {
		t.Fatalf("offers went to %s and %s, want the two riders in distance order", r1, r2)
	}

	third := w.readyOrder(t)
	if err := w.dispatch.OfferToNextRider(w.ctx, third.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers WHERE order_id = $1`, third.ID).Scan(&n)
	if n != 0 {
		t.Fatal("no rider has a free slot, so no offer may be made")
	}
}

func TestNobodyOnlineMeansNoOffer(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	if _, err := w.pool.Exec(w.ctx, `UPDATE restaurants SET lat = 40, lng = -74`); err != nil { // far from every rider
		t.Fatal(err)
	}
	o := w.readyOrder(t)
	if err := w.dispatch.OfferToNextRider(w.ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers`).Scan(&n)
	if n != 0 || w.load(t, w.riders[0].ID) != 0 {
		t.Fatalf("offers=%d load=%d, want none", n, w.load(t, w.riders[0].ID))
	}
}

// Many orders compete for few slots at once: capacity must hold and no order may get two riders.
func TestManyOrdersFewSlotsNeverOverbook(t *testing.T) {
	const riders, capacity, orders = 10, 2, 60
	w := newDispatchWorld(t, riders, capacity)
	ready := make([]domain.Order, orders)
	for i := range ready {
		ready[i] = w.readyOrder(t)
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, o := range ready {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := w.dispatch.OfferToNextRider(w.ctx, o.ID); err != nil {
				t.Errorf("offer: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	var offers int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers WHERE status = 'PENDING'`).Scan(&offers)
	if offers != riders*capacity {
		t.Fatalf("pending offers = %d, want exactly %d (every slot used, none twice)", offers, riders*capacity)
	}
	for _, r := range w.riders {
		if got := w.load(t, r.ID); got != capacity {
			t.Fatalf("rider load %d, want %d", got, capacity)
		}
	}

	// Every rider accepts everything offered to them, all at once.
	for _, r := range w.riders {
		list, err := w.dispatch.ListOffers(w.ctx, w.principal(r), r.ID)
		if err != nil || len(list) != capacity {
			t.Fatalf("rider has %d offers (%v), want %d", len(list), err, capacity)
		}
		for _, off := range list {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := w.dispatch.Accept(w.ctx, w.principal(r), r.ID, off.ID); err != nil {
					t.Errorf("accept: %v", err)
				}
			}()
		}
	}
	wg.Wait()

	var assigned, overbooked, doubled int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM orders WHERE rider_id IS NOT NULL`).Scan(&assigned)
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM (SELECT rider_id FROM orders WHERE rider_id IS NOT NULL GROUP BY rider_id HAVING count(*) > $1) x`, capacity).Scan(&overbooked)
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM (SELECT order_id FROM offers WHERE status = 'ACCEPTED' GROUP BY order_id HAVING count(*) > 1) x`).Scan(&doubled)
	if assigned != riders*capacity || overbooked != 0 || doubled != 0 {
		t.Fatalf("assigned=%d overbooked riders=%d orders with two riders=%d", assigned, overbooked, doubled)
	}
}

func TestParallelAcceptsOfOneOfferAssignOnce(t *testing.T) {
	w := newDispatchWorld(t, 1, 2)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, _ := w.offerFor(t, o.ID, "PENDING")
	rider := w.riders[0]

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := w.dispatch.Accept(w.ctx, w.principal(rider), rider.ID, offerID); err != nil {
				t.Errorf("accept: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if w.assigned(t, o.ID) != rider.ID || w.load(t, rider.ID) != 1 {
		t.Fatalf("assigned=%q load=%d", w.assigned(t, o.ID), w.load(t, rider.ID))
	}
	var n int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers WHERE status = 'ACCEPTED'`).Scan(&n)
	if n != 1 {
		t.Fatalf("accepted offers = %d, want 1", n)
	}
}

func TestLateAcceptIsRejectedEvenBeforeTheExpiryJobRuns(t *testing.T) {
	w := newDispatchWorld(t, 2, 1)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, riderID := w.offerFor(t, o.ID, "PENDING")
	late := w.riders[0]
	w.expireNow(t, offerID) // 30s passed; the expiry job has not run yet

	_, err := w.dispatch.Accept(w.ctx, w.principal(late), riderID, offerID)
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("late accept: got %v, want conflict", err)
	}
	if w.assigned(t, o.ID) != "" {
		t.Fatal("a late accept must not assign the order")
	}

	// The expiry job then frees the slot and re-offers to the next rider.
	if err := w.dispatch.ExpireOffer(w.ctx, offerID); err != nil {
		t.Fatal(err)
	}
	if w.load(t, late.ID) != 0 {
		t.Fatalf("expired offer must free the slot, load = %d", w.load(t, late.ID))
	}
	if err := w.dispatch.OfferToNextRider(w.ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, next := w.offerFor(t, o.ID, "PENDING"); next != w.riders[1].ID {
		t.Fatalf("re-offered to %s, want the next rider %s (the one who timed out is skipped)", next, w.riders[1].ID)
	}
	if _, err := w.dispatch.Accept(w.ctx, w.principal(late), late.ID, offerID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accept after expiry: got %v, want conflict", err)
	}
}

func TestParallelExpiryFreesTheSlotOnceAndReoffersOnce(t *testing.T) {
	w := newDispatchWorld(t, 2, 1)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, riderID := w.offerFor(t, o.ID, "PENDING")
	w.expireNow(t, offerID)
	before := w.queue.offerJobs()

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := w.dispatch.ExpireOffer(w.ctx, offerID); err != nil {
				t.Errorf("expire: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if w.load(t, riderID) != 0 || w.queue.offerJobs()-before != 1 {
		t.Fatalf("load=%d re-offer jobs=%d, want 0 and 1", w.load(t, riderID), w.queue.offerJobs()-before)
	}
}

func TestExpiryBeforeTheDeadlineDoesNothing(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, riderID := w.offerFor(t, o.ID, "PENDING")
	if err := w.dispatch.ExpireOffer(w.ctx, offerID); err != nil {
		t.Fatal(err)
	}
	if w.load(t, riderID) != 1 {
		t.Fatal("an offer still inside its 30s must keep its slot")
	}
}

func TestOnlyTheOfferedRiderCanSeeOrAcceptTheOffer(t *testing.T) {
	w := newDispatchWorld(t, 2, 1)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, _ := w.offerFor(t, o.ID, "PENDING")
	other := w.riders[1]

	if _, err := w.dispatch.Accept(w.ctx, w.principal(other), other.ID, offerID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("someone else's offer: got %v, want not found", err)
	}
	if _, err := w.dispatch.Accept(w.ctx, w.principal(other), w.riders[0].ID, offerID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("accepting as another rider: got %v, want forbidden", err)
	}
	if list, err := w.dispatch.ListOffers(w.ctx, w.principal(other), other.ID); err != nil || len(list) != 0 {
		t.Fatalf("other rider sees %d offers (%v)", len(list), err)
	}
	if _, err := w.dispatch.ListOffers(w.ctx, w.principal(other), w.riders[0].ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("listing another rider's offers: got %v, want forbidden", err)
	}
	if w.assigned(t, o.ID) != "" {
		t.Fatal("order must stay unassigned")
	}
}

func TestListOffersHidesExpiredOnes(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	rider := w.riders[0]
	list, _ := w.dispatch.ListOffers(w.ctx, w.principal(rider), rider.ID)
	if len(list) != 1 || list[0].OrderID != o.ID {
		t.Fatalf("offers: %+v", list)
	}
	w.expireNow(t, list[0].ID)
	if list, _ = w.dispatch.ListOffers(w.ctx, w.principal(rider), rider.ID); len(list) != 0 {
		t.Fatalf("an expired offer must not be listed: %+v", list)
	}
}

func TestCancellingAnOrderClosesItsOfferAndFreesTheSlot(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	o := w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, o.ID)
	offerID, riderID := w.offerFor(t, o.ID, "PENDING")
	admin := domain.Principal{UserID: "00000000-0000-4000-8000-000000000001", Role: domain.RoleAdmin}

	if _, err := w.orders.UpdateStatus(w.ctx, admin, o.ID, domain.OrderCancelled); err != nil {
		t.Fatal(err)
	}
	if w.load(t, riderID) != 0 {
		t.Fatalf("load = %d, want 0", w.load(t, riderID))
	}
	w.offerFor(t, o.ID, "CANCELLED")
	if _, err := w.dispatch.Accept(w.ctx, w.principal(w.riders[0]), riderID, offerID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accept after cancel: got %v, want conflict", err)
	}
}

func TestDeliveringFreesTheSlotForTheNextOrder(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	first, second := w.readyOrder(t), w.readyOrder(t)
	rider := w.riders[0]
	w.dispatch.OfferToNextRider(w.ctx, first.ID)
	offerID, _ := w.offerFor(t, first.ID, "PENDING")
	if _, err := w.dispatch.Accept(w.ctx, w.principal(rider), rider.ID, offerID); err != nil {
		t.Fatal(err)
	}

	w.dispatch.OfferToNextRider(w.ctx, second.ID) // rider is full
	var n int
	w.pool.QueryRow(w.ctx, `SELECT count(*) FROM offers WHERE order_id = $1`, second.ID).Scan(&n)
	if n != 0 {
		t.Fatal("a full rider must not get a second order")
	}

	for _, to := range []domain.OrderStatus{domain.OrderPickedUp, domain.OrderDelivered} {
		if _, err := w.orders.UpdateStatus(w.ctx, w.principal(rider), first.ID, to); err != nil {
			t.Fatalf("→%s: %v", to, err)
		}
		if to == domain.OrderPickedUp && w.load(t, rider.ID) != 1 {
			t.Fatal("slot must stay held until delivery")
		}
	}
	if w.load(t, rider.ID) != 0 {
		t.Fatalf("load after delivery = %d, want 0", w.load(t, rider.ID))
	}
	if err := w.dispatch.OfferToNextRider(w.ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	w.offerFor(t, second.ID, "PENDING")
}

func TestSweepRequeuesLapsedOffersAndWaitingOrders(t *testing.T) {
	w := newDispatchWorld(t, 1, 1)
	offered, stuck := w.readyOrder(t), w.readyOrder(t)
	w.dispatch.OfferToNextRider(w.ctx, offered.ID)
	offerID, _ := w.offerFor(t, offered.ID, "PENDING")
	w.expireNow(t, offerID)
	w.queue.expires, w.queue.offers = nil, nil

	if err := w.dispatch.Sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	if len(w.queue.expires) != 1 || w.queue.expires[0] != offerID {
		t.Fatalf("expiry jobs: %v", w.queue.expires)
	}
	if len(w.queue.offers) != 1 || w.queue.offers[0] != stuck.ID {
		t.Fatalf("offer jobs: %v, want only the order with no offer", w.queue.offers)
	}
}
