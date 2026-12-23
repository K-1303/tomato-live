package usecase

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

const (
	webhookTolerance = 300 * time.Second
	paymentSucceeded = "payment.succeeded"
)

type PaymentRepo interface {
	LockOrder(ctx context.Context, id string) (domain.Order, error)
	InsertPaymentEvent(ctx context.Context, eventID, orderID string, amountCents int64) (inserted bool, err error)
	SetOrderPaid(ctx context.Context, id string) error
}

type Payments struct {
	tx     Tx
	repo   PaymentRepo
	secret []byte
	now    func() time.Time
}

func NewPayments(tx Tx, repo PaymentRepo, webhookSecret []byte) *Payments {
	return &Payments{tx: tx, repo: repo, secret: append([]byte(nil), webhookSecret...), now: time.Now}
}

type webhookEvent struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		OrderID string  `json:"order_id"`
		Amount  float64 `json:"amount"`
	} `json:"data"`
}

// HandleWebhook takes the raw body because the signature covers its exact bytes,
// so verifying and parsing happen here together.
func (u *Payments) HandleWebhook(ctx context.Context, rawBody []byte, signature string) error {
	if err := u.verify(rawBody, signature); err != nil {
		return err
	}
	var ev webhookEvent
	if err := json.Unmarshal(rawBody, &ev); err != nil {
		return domain.NewError(domain.ErrInvalid, "webhook body is not valid JSON")
	}
	orderID := strings.ToLower(ev.Data.OrderID)
	cents, exact := domain.ToCents(ev.Data.Amount)
	switch {
	case ev.ID == "" || len(ev.ID) > 255:
		return domain.NewError(domain.ErrInvalid, "id is required (at most 255 characters)")
	case ev.Type != paymentSucceeded:
		return domain.NewError(domain.ErrInvalid, "unsupported event type; only %s is handled", paymentSucceeded)
	case !domain.IsUUID(orderID):
		return domain.NewError(domain.ErrInvalid, "data.order_id must be a UUID")
	case !exact || cents <= 0:
		return domain.NewError(domain.ErrInvalid, "data.amount must be positive with at most 2 decimals")
	}

	return u.tx.Do(ctx, func(ctx context.Context) error {
		order, err := u.repo.LockOrder(ctx, orderID)
		if errors.Is(err, domain.ErrNotFound) {
			return errOrderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		inserted, err := u.repo.InsertPaymentEvent(ctx, ev.ID, orderID, cents)
		if err != nil {
			return fmt.Errorf("store payment event: %w", err)
		}
		switch {
		case !inserted:
			return domain.NewError(domain.ErrConflict, "this event was already processed")
		case order.Status == domain.OrderCancelled:
			return domain.NewError(domain.ErrConflict, "the order is cancelled")
		case order.Paid:
			return domain.NewError(domain.ErrConflict, "the order is already paid")
		case cents != order.TotalCents:
			return domain.NewError(domain.ErrInvalid, "amount does not match the order total")
		}
		if err := u.repo.SetOrderPaid(ctx, orderID); err != nil {
			return fmt.Errorf("mark order paid: %w", err)
		}
		return nil
	})
}

// verify checks X-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>.
func (u *Payments) verify(body []byte, header string) error {
	unauthorized := func(msg string) error { return domain.NewError(domain.ErrUnauthenticated, "%s", msg) }

	var ts string
	var candidates []string
	for _, part := range strings.Split(header, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case ok && key == "t":
			ts = value
		case ok && key == "v1":
			candidates = append(candidates, value)
		}
	}
	signedAt, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(candidates) == 0 {
		return unauthorized("missing or malformed X-Signature header")
	}

	mac := hmac.New(sha256.New, u.secret)
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	valid := false
	for _, c := range candidates {
		if got, err := hex.DecodeString(c); err == nil && hmac.Equal(got, want) {
			valid = true
		}
	}
	if !valid {
		return unauthorized("invalid signature")
	}
	if age := u.now().Sub(time.Unix(signedAt, 0)); age > webhookTolerance || age < -webhookTolerance {
		return unauthorized("signature timestamp is outside the allowed window")
	}
	return nil
}
