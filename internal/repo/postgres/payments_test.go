package postgres_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/handlers"
	"github.com/tomato-live/backend/internal/usecase"
)

const webhookSecret = "whsec_aiopen_r2_test"

func amount(cents int64) string { return fmt.Sprintf("%.2f", float64(cents)/100) }

func eventJSON(eventID string, o domain.Order, amount string) string {
	return fmt.Sprintf(`{"id":%q,"type":"payment.succeeded","data":{"order_id":%q,"amount":%s}}`, eventID, o.ID, amount)
}

// signHeader is written separately from the production code on purpose.
func signHeader(secret string, at time.Time, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	ts := strconv.FormatInt(at.Unix(), 10)
	mac.Write([]byte(ts + "." + body))
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func (w world) webhook(body string) error {
	return w.payments.HandleWebhook(w.ctx, []byte(body), signHeader(webhookSecret, time.Now(), body))
}

func (w world) pay(t *testing.T, o domain.Order, eventID string) {
	t.Helper()
	if err := w.webhook(eventJSON(eventID, o, amount(o.TotalCents))); err != nil {
		t.Fatalf("pay: %v", err)
	}
}

func (w world) newOrder(t *testing.T, key string) domain.Order {
	t.Helper()
	o, _, err := w.orders.Create(w.ctx, w.input(0, key, 2))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func (w world) isPaid(t *testing.T, id string) bool {
	t.Helper()
	var paid bool
	if err := w.pool.QueryRow(w.ctx, `SELECT paid FROM orders WHERE id = $1`, id).Scan(&paid); err != nil {
		t.Fatal(err)
	}
	return paid
}

func TestParallelReplaysOfOneEventPayOnce(t *testing.T) {
	w := newWorld(t, 1)
	order := w.newOrder(t, "k")
	body := eventJSON("evt-1", order, amount(order.TotalCents))

	const parallel = 25
	errs := make([]error, parallel)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = w.webhook(body)
		}()
	}
	close(start)
	wg.Wait()

	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, domain.ErrConflict):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || w.count(t, "payment_events") != 1 || !w.isPaid(t, order.ID) {
		t.Fatalf("successes=%d events=%d paid=%v, want 1, 1, true", ok, w.count(t, "payment_events"), w.isPaid(t, order.ID))
	}
}

func TestDifferentEventsForOneOrderPayOnce(t *testing.T) {
	w := newWorld(t, 1)
	order := w.newOrder(t, "k")
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.webhook(eventJSON(fmt.Sprintf("evt-%d", i), order, amount(order.TotalCents))); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			} else if !errors.Is(err, domain.ErrConflict) {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	// The rejected attempts roll back, so only the winner's event is stored.
	if ok != 1 || w.count(t, "payment_events") != 1 {
		t.Fatalf("successes=%d stored events=%d, want 1 and 1", ok, w.count(t, "payment_events"))
	}
}

func TestRejectedWebhookDoesNotBurnTheEventID(t *testing.T) {
	w := newWorld(t, 1)
	order := w.newOrder(t, "k")

	if err := w.webhook(eventJSON("evt-1", order, "1.00")); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("wrong amount: got %v, want invalid", err)
	}
	if w.count(t, "payment_events") != 0 || w.isPaid(t, order.ID) {
		t.Fatal("a rejected webhook must store nothing")
	}
	if err := w.webhook(eventJSON("evt-1", order, amount(order.TotalCents))); err != nil {
		t.Fatalf("same event id with the right amount: %v", err)
	}
}

func TestOrderCannotBeAcceptedUntilPaid(t *testing.T) {
	w := newWorld(t, 1)
	order := w.newOrder(t, "k")
	restaurant := w.principal(w.restaurant)

	if _, err := w.orders.UpdateStatus(w.ctx, restaurant, order.ID, domain.OrderAccepted); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accept before payment: got %v, want conflict", err)
	}
	w.pay(t, order, "evt-1")
	if got, err := w.orders.UpdateStatus(w.ctx, restaurant, order.ID, domain.OrderAccepted); err != nil || got.Status != domain.OrderAccepted || !got.Paid {
		t.Fatalf("accept after payment: %+v, %v", got, err)
	}
}

// Payment and cancel hit the same order at once. Whatever the interleaving, the order must end
// up paid exactly when the webhook reported success.
func TestPaymentRacingCancelStaysConsistent(t *testing.T) {
	w := newWorld(t, 1)
	customer := w.principal(w.customers[0])
	for round := 0; round < 40; round++ {
		order := w.newOrder(t, fmt.Sprintf("round-%d", round))
		var payErr, cancelErr error
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			payErr = w.webhook(eventJSON(fmt.Sprintf("evt-%d", round), order, amount(order.TotalCents)))
		}()
		go func() {
			defer wg.Done()
			<-start
			_, cancelErr = w.orders.UpdateStatus(w.ctx, customer, order.ID, domain.OrderCancelled)
		}()
		close(start)
		wg.Wait()

		if cancelErr != nil {
			t.Fatalf("round %d: cancelling a PLACED order must always work: %v", round, cancelErr)
		}
		if paid := w.isPaid(t, order.ID); paid != (payErr == nil) {
			t.Fatalf("round %d: paid=%v but webhook error=%v", round, paid, payErr)
		}
		if payErr != nil && !errors.Is(payErr, domain.ErrConflict) {
			t.Fatalf("round %d: unexpected webhook error %v", round, payErr)
		}
	}
}

// Real router, real usecases, real Postgres, and signatures computed independently of the usecase.
func TestWebhookOverHTTP(t *testing.T) {
	w := newWorld(t, 1)
	router := handlers.NewRouter(handlers.Deps{Auth: w.auth, Orders: w.orders, Payments: w.payments})
	order := w.newOrder(t, "k")

	post := func(body, signature string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook", strings.NewReader(body))
		if signature != "" {
			req.Header.Set("X-Signature", signature)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		out, _ := io.ReadAll(rec.Body)
		return rec.Code, string(out)
	}
	status := func(as usecase.CreatedActor, to string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/orders/"+order.ID+"/status", strings.NewReader(`{"status":"`+to+`"}`))
		req.Header.Set("Authorization", "Bearer "+as.Token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}

	// Awkward whitespace on purpose: the signature must be checked on the exact bytes received.
	body := "{\n  \"id\": \"evt-http\",\n  \"type\": \"payment.succeeded\",\n  \"data\": { \"order_id\": \"" + order.ID + "\", \"amount\": " + amount(order.TotalCents) + " }\n}\n"
	now := time.Now()

	if code := status(w.restaurant, "ACCEPTED"); code != http.StatusConflict {
		t.Fatalf("accept before payment: got %d, want 409", code)
	}
	wrongAmount := strings.Replace(body, amount(order.TotalCents), "1.00", 1)
	steps := []struct {
		name, body, sig string
		want            int
	}{
		{"no signature", body, "", http.StatusUnauthorized},
		{"forged", body, signHeader("wrong-secret", now, body), http.StatusUnauthorized},
		{"body changed after signing", body + " ", signHeader(webhookSecret, now, body), http.StatusUnauthorized},
		{"stale (1 hour)", body, signHeader(webhookSecret, now.Add(-time.Hour), body), http.StatusUnauthorized},
		{"validly signed but wrong amount", wrongAmount, signHeader(webhookSecret, now, wrongAmount), http.StatusBadRequest},
		{"valid", body, signHeader(webhookSecret, now, body), http.StatusOK},
		{"replay, same signature", body, signHeader(webhookSecret, now, body), http.StatusConflict},
		{"replay, fresh signature", body, signHeader(webhookSecret, now.Add(time.Second), body), http.StatusConflict},
	}
	for _, step := range steps {
		if code, resp := post(step.body, step.sig); code != step.want {
			t.Fatalf("%s: got %d %s, want %d", step.name, code, resp, step.want)
		}
	}
	if w.count(t, "payment_events") != 1 || !w.isPaid(t, order.ID) {
		t.Fatal("exactly one event should be stored and the order paid")
	}
	if code := status(w.restaurant, "ACCEPTED"); code != http.StatusOK {
		t.Fatalf("accept after payment: got %d, want 200", code)
	}
}
