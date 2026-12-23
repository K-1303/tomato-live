package postgres

import (
	"context"

	"github.com/tomato-live/backend/internal/repo/postgres/dbgen"
	"github.com/tomato-live/backend/internal/usecase"
)

var _ usecase.PaymentRepo = (*Store)(nil)

// InsertPaymentEvent returns false if the event id was already stored.
func (s *Store) InsertPaymentEvent(ctx context.Context, eventID, orderID string, amountCents int64) (bool, error) {
	oid, err := toUUID(orderID)
	if err != nil {
		return false, err
	}
	n, err := s.q(ctx).InsertPaymentEvent(ctx, dbgen.InsertPaymentEventParams{ID: eventID, OrderID: oid, AmountCents: amountCents})
	return n == 1, err
}

func (s *Store) SetOrderPaid(ctx context.Context, id string) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).SetOrderPaid(ctx, uid)
}
