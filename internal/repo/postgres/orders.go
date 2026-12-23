package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/repo/postgres/dbgen"
	"github.com/tomato-live/backend/internal/usecase"
)

var _ usecase.OrderRepo = (*Store)(nil)

// storedItem is the JSON shape in orders.items.
type storedItem struct {
	Name       string `json:"name"`
	Qty        int    `json:"qty"`
	PriceCents int64  `json:"price_cents"`
}

// ReserveIdempotencyKey returns false if the key exists; it waits if another transaction is claiming it.
func (s *Store) ReserveIdempotencyKey(ctx context.Context, customerID, key, requestHash, orderID string) (bool, error) {
	cid, err := toUUID(customerID)
	if err != nil {
		return false, err
	}
	oid, err := toUUID(orderID)
	if err != nil {
		return false, err
	}
	n, err := s.q(ctx).ReserveIdempotencyKey(ctx, dbgen.ReserveIdempotencyKeyParams{
		CustomerID: cid, Key: key, RequestHash: requestHash, OrderID: oid,
	})
	return n == 1, err
}

func (s *Store) GetIdempotencyKey(ctx context.Context, customerID, key string) (requestHash, orderID string, err error) {
	cid, err := toUUID(customerID)
	if err != nil {
		return "", "", err
	}
	row, err := s.q(ctx).GetIdempotencyKey(ctx, dbgen.GetIdempotencyKeyParams{CustomerID: cid, Key: key})
	if err != nil {
		return "", "", notFoundOr(err)
	}
	return row.RequestHash, uuidString(row.OrderID), nil
}

func (s *Store) RestaurantExists(ctx context.Context, id string) (bool, error) {
	uid, err := toUUID(id)
	if err != nil {
		return false, err
	}
	return s.q(ctx).RestaurantExists(ctx, uid)
}

func (s *Store) CreateOrder(ctx context.Context, o domain.Order) error {
	id, err := toUUID(o.ID)
	if err != nil {
		return err
	}
	customer, err := toUUID(o.CustomerID)
	if err != nil {
		return err
	}
	restaurant, err := toUUID(o.RestaurantID)
	if err != nil {
		return err
	}
	items := make([]storedItem, len(o.Items))
	for i, it := range o.Items {
		items[i] = storedItem{it.Name, it.Qty, it.PriceCents}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return s.q(ctx).CreateOrder(ctx, dbgen.CreateOrderParams{
		ID: id, CustomerID: customer, RestaurantID: restaurant, Status: string(o.Status),
		TotalCents: o.TotalCents, Items: raw, DropLat: o.DropLat, DropLng: o.DropLng,
	})
}

func (s *Store) GetOrder(ctx context.Context, id string) (domain.Order, error) {
	uid, err := toUUID(id)
	if err != nil {
		return domain.Order{}, err
	}
	row, err := s.q(ctx).GetOrder(ctx, uid)
	if err != nil {
		return domain.Order{}, notFoundOr(err)
	}
	return toOrder(row)
}

func (s *Store) LockOrder(ctx context.Context, id string) (domain.Order, error) {
	uid, err := toUUID(id)
	if err != nil {
		return domain.Order{}, err
	}
	row, err := s.q(ctx).LockOrder(ctx, uid)
	if err != nil {
		return domain.Order{}, notFoundOr(err)
	}
	return toOrder(row)
}

func (s *Store) SetOrderStatus(ctx context.Context, id string, status domain.OrderStatus) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).SetOrderStatus(ctx, dbgen.SetOrderStatusParams{ID: uid, Status: string(status)})
}

func (s *Store) AddOrderEvent(ctx context.Context, orderID string, from, to domain.OrderStatus, actorID string) error {
	oid, err := toUUID(orderID)
	if err != nil {
		return err
	}
	aid, err := toUUID(actorID)
	if err != nil {
		return err
	}
	return s.q(ctx).AddOrderEvent(ctx, dbgen.AddOrderEventParams{
		OrderID: oid, FromStatus: string(from), ToStatus: string(to), ActorID: aid,
	})
}

func toOrder(row dbgen.Order) (domain.Order, error) {
	var stored []storedItem
	if err := json.Unmarshal(row.Items, &stored); err != nil {
		return domain.Order{}, fmt.Errorf("decode order items: %w", err)
	}
	items := make([]domain.OrderItem, len(stored))
	for i, it := range stored {
		items[i] = domain.OrderItem{Name: it.Name, Qty: it.Qty, PriceCents: it.PriceCents}
	}
	o := domain.Order{
		ID:           uuidString(row.ID),
		CustomerID:   uuidString(row.CustomerID),
		RestaurantID: uuidString(row.RestaurantID),
		Status:       domain.OrderStatus(row.Status),
		TotalCents:   row.TotalCents,
		Items:        items,
		DropLat:      row.DropLat,
		DropLng:      row.DropLng,
		Paid:         row.Paid,
		CreatedAt:    row.CreatedAt.Time,
		UpdatedAt:    row.UpdatedAt.Time,
	}
	if row.RiderID.Valid {
		o.RiderID = uuidString(row.RiderID)
	}
	return o, nil
}

func notFoundOr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	return err
}

func uuidString(u pgtype.UUID) string {
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
