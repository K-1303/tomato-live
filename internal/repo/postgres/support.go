package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

var _ usecase.SupportRepo = (*Store)(nil)

func (s *Store) OrderTimeline(ctx context.Context, orderID string) (domain.Timeline, error) {
	id, err := toUUID(orderID)
	if err != nil {
		return domain.Timeline{}, err
	}
	row, err := s.q(ctx).OrderTimeline(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Timeline{}, domain.ErrNotFound
		}
		return domain.Timeline{}, err
	}
	t := domain.Timeline{
		Status:      domain.OrderStatus(row.Status),
		Paid:        row.Paid,
		CreatedAt:   row.CreatedAt.Time,
		StatusSince: row.StatusSince.Time,
	}
	if row.PaidAt.Valid {
		v := row.PaidAt.Time
		t.PaidAt = &v
	}
	if row.AssignedAt.Valid {
		v := row.AssignedAt.Time
		t.AssignedAt = &v
	}
	return t, nil
}
