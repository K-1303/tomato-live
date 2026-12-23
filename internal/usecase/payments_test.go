package usecase

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

const secret = "whsec_aiopen_r2_test"

var fixedNow = time.Unix(1_800_000_000, 0)

type fakePaymentRepo struct {
	*fakeOrderRepo
	events map[string]bool
}

func (f *fakePaymentRepo) InsertPaymentEvent(_ context.Context, id, _ string, _ int64) (bool, error) {
	if f.events[id] {
		return false, nil
	}
	f.events[id] = true
	return true, nil
}

func (f *fakePaymentRepo) SetOrderPaid(_ context.Context, id string) error {
	markPaid(f.fakeOrderRepo, id)
	return nil
}

func sign(key string, at time.Time, body string) string {
	mac := hmac.New(sha256.New, []byte(key))
	ts := strconv.FormatInt(at.Unix(), 10)
	mac.Write([]byte(ts + "." + body))
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func eventBody(id, orderID string, amount string) string {
	return fmt.Sprintf(`{"id":%q,"type":"payment.succeeded","data":{"order_id":%q,"amount":%s}}`, id, orderID, amount)
}

type paymentEnv struct {
	uc    *Payments
	repo  *fakePaymentRepo
	order domain.Order // total 22.99
}

func newPaymentEnv(t *testing.T) paymentEnv {
	t.Helper()
	orderRepo := newFakeOrderRepo()
	order := placedOrder(t, orderRepo)
	repo := &fakePaymentRepo{fakeOrderRepo: orderRepo, events: map[string]bool{}}
	uc := NewPayments(&fakeTx{}, repo, []byte(secret))
	uc.now = func() time.Time { return fixedNow }
	return paymentEnv{uc, repo, order}
}

func (e paymentEnv) send(body string) error {
	return e.uc.HandleWebhook(context.Background(), []byte(body), sign(secret, fixedNow, body))
}

func (e paymentEnv) paid() bool { return e.repo.orders[e.order.ID].Paid }

func TestWebhookMarksOrderPaid(t *testing.T) {
	e := newPaymentEnv(t)
	if err := e.send(eventBody("evt-1", e.order.ID, "22.99")); err != nil {
		t.Fatal(err)
	}
	if !e.paid() {
		t.Fatal("order should be paid")
	}
}

func TestWebhookSignatureChecks(t *testing.T) {
	unix := strconv.FormatInt(fixedNow.Unix(), 10)
	tests := map[string]struct {
		build  func(body string) (sentBody, header string)
		wantOK bool
	}{
		"valid":                {func(b string) (string, string) { return b, sign(secret, fixedNow, b) }, true},
		"forged: wrong secret": {func(b string) (string, string) { return b, sign("not-the-secret", fixedNow, b) }, false},
		"tampered body":        {func(b string) (string, string) { return b + " ", sign(secret, fixedNow, b) }, false},
		"no header":            {func(b string) (string, string) { return b, "" }, false},
		"malformed header":     {func(b string) (string, string) { return b, "garbage" }, false},
		"no v1 part":           {func(b string) (string, string) { return b, "t=" + unix }, false},
		"no t part":            {func(b string) (string, string) { return b, "v1=" + sign(secret, fixedNow, b)[len("t="+unix+",v1="):] }, false},
		"non-hex v1":           {func(b string) (string, string) { return b, "t=" + unix + ",v1=zzzz" }, false},
		"t does not match v1": {func(b string) (string, string) {
			return b, "t=" + strconv.FormatInt(fixedNow.Unix()+1, 10) + sign(secret, fixedNow, b)[len("t="+unix):]
		}, false},
		"stale by 301s":         {func(b string) (string, string) { return b, sign(secret, fixedNow.Add(-301*time.Second), b) }, false},
		"too far in the future": {func(b string) (string, string) { return b, sign(secret, fixedNow.Add(301*time.Second), b) }, false},
		"stale but within 300s": {func(b string) (string, string) { return b, sign(secret, fixedNow.Add(-299*time.Second), b) }, true},
		"bad v1 plus a good v1": {func(b string) (string, string) {
			return b, sign(secret, fixedNow, b) + ",v1=" + hex.EncodeToString([]byte("bad"))
		}, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			e := newPaymentEnv(t)
			body, header := tc.build(eventBody("evt-1", e.order.ID, "22.99"))
			err := e.uc.HandleWebhook(context.Background(), []byte(body), header)
			switch {
			case tc.wantOK && (err != nil || !e.paid()):
				t.Fatalf("want accepted, got %v (paid=%v)", err, e.paid())
			case !tc.wantOK && !errors.Is(err, domain.ErrUnauthenticated):
				t.Fatalf("want unauthenticated, got %v", err)
			case !tc.wantOK && (e.paid() || len(e.repo.events) != 0):
				t.Fatal("a rejected webhook must change nothing")
			}
		})
	}
}

func TestWebhookBadSignatureBeatsBadBody(t *testing.T) {
	e := newPaymentEnv(t)
	err := e.uc.HandleWebhook(context.Background(), []byte("not json"), "t=1,v1=00")
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("got %v, want unauthenticated before any parsing", err)
	}
}

func TestWebhookBodyValidation(t *testing.T) {
	e := newPaymentEnv(t)
	id := e.order.ID
	bodies := map[string]string{
		"not json":          `not json`,
		"missing id":        `{"type":"payment.succeeded","data":{"order_id":"` + id + `","amount":22.99}}`,
		"wrong type":        `{"id":"e","type":"payment.failed","data":{"order_id":"` + id + `","amount":22.99}}`,
		"order id not uuid": eventBody("e", "abc", "22.99"),
		"zero amount":       eventBody("e", id, "0"),
		"negative amount":   eventBody("e", id, "-5"),
		"three decimals":    eventBody("e", id, "22.999"),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			if err := e.send(body); !errors.Is(err, domain.ErrInvalid) {
				t.Fatalf("got %v, want invalid", err)
			}
		})
	}
	if e.paid() || len(e.repo.events) != 0 {
		t.Fatal("invalid events must change nothing")
	}
}

func TestWebhookOrderOutcomes(t *testing.T) {
	t.Run("unknown order", func(t *testing.T) {
		e := newPaymentEnv(t)
		err := e.send(eventBody("e", "99999999-9999-4999-8999-999999999999", "22.99"))
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("wrong amount", func(t *testing.T) {
		e := newPaymentEnv(t)
		if err := e.send(eventBody("e", e.order.ID, "22.98")); !errors.Is(err, domain.ErrInvalid) || e.paid() {
			t.Fatalf("got %v, paid=%v", err, e.paid())
		}
	})
	t.Run("replayed event id", func(t *testing.T) {
		e := newPaymentEnv(t)
		body := eventBody("evt-1", e.order.ID, "22.99")
		if err := e.send(body); err != nil {
			t.Fatal(err)
		}
		if err := e.send(body); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("replay: got %v, want conflict", err)
		}
	})
	t.Run("second payment for a paid order", func(t *testing.T) {
		e := newPaymentEnv(t)
		e.send(eventBody("evt-1", e.order.ID, "22.99"))
		if err := e.send(eventBody("evt-2", e.order.ID, "22.99")); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("got %v, want conflict", err)
		}
	})
	t.Run("cancelled order", func(t *testing.T) {
		e := newPaymentEnv(t)
		o := e.repo.orders[e.order.ID]
		o.Status = domain.OrderCancelled
		e.repo.orders[e.order.ID] = o
		if err := e.send(eventBody("evt-1", e.order.ID, "22.99")); !errors.Is(err, domain.ErrConflict) || e.paid() {
			t.Fatalf("got %v, paid=%v", err, e.paid())
		}
	})
	t.Run("uppercase order id", func(t *testing.T) {
		e := newPaymentEnv(t)
		upper := []byte(e.order.ID)
		for i, c := range upper {
			if c >= 'a' && c <= 'f' {
				upper[i] = c - 32
			}
		}
		if err := e.send(eventBody("evt-1", string(upper), "22.99")); err != nil || !e.paid() {
			t.Fatalf("got %v, paid=%v", err, e.paid())
		}
	})
}
