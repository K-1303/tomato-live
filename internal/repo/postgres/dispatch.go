package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/repo/postgres/dbgen"
	"github.com/tomato-live/backend/internal/usecase"
)

var (
	_ usecase.DispatchRepo = (*Store)(nil)
	_ usecase.OrderRepo    = (*Store)(nil)
)

func (s *Store) RestaurantLocation(ctx context.Context, id string) (lat, lng float64, err error) {
	uid, err := toUUID(id)
	if err != nil {
		return 0, 0, err
	}
	row, err := s.q(ctx).RestaurantLocation(ctx, uid)
	if err != nil {
		return 0, 0, notFoundOr(err)
	}
	return row.Lat, row.Lng, nil
}

// ReserveRiderSlot is atomic: false means the rider is at capacity, and load never exceeds it.
func (s *Store) ReserveRiderSlot(ctx context.Context, riderID string) (bool, error) {
	uid, err := toUUID(riderID)
	if err != nil {
		return false, err
	}
	n, err := s.q(ctx).ReserveRiderSlot(ctx, uid)
	return n == 1, err
}

func (s *Store) ReleaseRiderSlot(ctx context.Context, riderID string) error {
	uid, err := toUUID(riderID)
	if err != nil {
		return err
	}
	return s.q(ctx).ReleaseRiderSlot(ctx, uid)
}

func (s *Store) CreateOffer(ctx context.Context, o domain.Offer, now time.Time) error {
	id, err := toUUID(o.ID)
	if err != nil {
		return err
	}
	orderID, err := toUUID(o.OrderID)
	if err != nil {
		return err
	}
	riderID, err := toUUID(o.RiderID)
	if err != nil {
		return err
	}
	return s.q(ctx).CreateOffer(ctx, dbgen.CreateOfferParams{
		ID: id, OrderID: orderID, RiderID: riderID,
		ExpiresAt: pgtype.Timestamptz{Time: o.ExpiresAt, Valid: true},
		CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
	})
}

func (s *Store) GetOffer(ctx context.Context, id string) (domain.Offer, error) {
	uid, err := toUUID(id)
	if err != nil {
		return domain.Offer{}, err
	}
	row, err := s.q(ctx).GetOffer(ctx, uid)
	if err != nil {
		return domain.Offer{}, notFoundOr(err)
	}
	return toOffer(row), nil
}

func (s *Store) LockOffer(ctx context.Context, id string) (domain.Offer, error) {
	uid, err := toUUID(id)
	if err != nil {
		return domain.Offer{}, err
	}
	row, err := s.q(ctx).LockOffer(ctx, uid)
	if err != nil {
		return domain.Offer{}, notFoundOr(err)
	}
	return toOffer(row), nil
}

func (s *Store) SetOfferStatus(ctx context.Context, id string, status domain.OfferStatus) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).SetOfferStatus(ctx, dbgen.SetOfferStatusParams{ID: uid, Status: string(status)})
}

func (s *Store) HasPendingOffer(ctx context.Context, orderID string) (bool, error) {
	uid, err := toUUID(orderID)
	if err != nil {
		return false, err
	}
	return s.q(ctx).HasPendingOffer(ctx, uid)
}

func (s *Store) RecentlyOfferedRiders(ctx context.Context, orderID string, since time.Time) (map[string]bool, error) {
	uid, err := toUUID(orderID)
	if err != nil {
		return nil, err
	}
	ids, err := s.q(ctx).RecentlyOfferedRiderIDs(ctx, dbgen.RecentlyOfferedRiderIDsParams{
		OrderID: uid, CreatedAt: pgtype.Timestamptz{Time: since, Valid: true},
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[uuidString(id)] = true
	}
	return out, nil
}

// CancelPendingOffer cancels the order's open offer and returns its rider, or "" if none.
func (s *Store) CancelPendingOffer(ctx context.Context, orderID string) (string, error) {
	uid, err := toUUID(orderID)
	if err != nil {
		return "", err
	}
	riders, err := s.q(ctx).CancelPendingOffer(ctx, uid)
	if err != nil || len(riders) == 0 {
		return "", err
	}
	return uuidString(riders[0]), nil
}

// AssignRider sets the order's rider; false if the order is no longer READY and unassigned.
func (s *Store) AssignRider(ctx context.Context, orderID, riderID string) (bool, error) {
	oid, err := toUUID(orderID)
	if err != nil {
		return false, err
	}
	rid, err := toUUID(riderID)
	if err != nil {
		return false, err
	}
	n, err := s.q(ctx).AssignRider(ctx, dbgen.AssignRiderParams{ID: oid, RiderID: rid})
	return n == 1, err
}

func (s *Store) PendingOffersForRider(ctx context.Context, riderID string, now time.Time) ([]domain.Offer, error) {
	uid, err := toUUID(riderID)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).PendingOffersForRider(ctx, dbgen.PendingOffersForRiderParams{
		RiderID: uid, ExpiresAt: pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Offer, len(rows))
	for i, r := range rows {
		out[i] = domain.Offer{ID: uuidString(r.ID), OrderID: uuidString(r.OrderID), RiderID: riderID, Status: domain.OfferPending, ExpiresAt: r.ExpiresAt.Time}
	}
	return out, nil
}

func (s *Store) OverdueOfferIDs(ctx context.Context, now time.Time, limit int) ([]string, error) {
	ids, err := s.q(ctx).OverduePendingOfferIDs(ctx, dbgen.OverduePendingOfferIDsParams{
		ExpiresAt: pgtype.Timestamptz{Time: now, Valid: true}, Limit: int32(limit),
	})
	return uuidStrings(ids), err
}

func (s *Store) WaitingOrderIDs(ctx context.Context, limit int) ([]string, error) {
	ids, err := s.q(ctx).WaitingOrderIDs(ctx, int32(limit))
	return uuidStrings(ids), err
}

func toOffer(row dbgen.Offer) domain.Offer {
	return domain.Offer{
		ID:        uuidString(row.ID),
		OrderID:   uuidString(row.OrderID),
		RiderID:   uuidString(row.RiderID),
		Status:    domain.OfferStatus(row.Status),
		ExpiresAt: row.ExpiresAt.Time,
	}
}

func uuidStrings(ids []pgtype.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = uuidString(id)
	}
	return out
}
