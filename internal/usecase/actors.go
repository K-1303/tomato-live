package usecase

import (
	"context"
	"errors"
	"fmt"

	"github.com/tomato-live/backend/internal/domain"
)

type Transaction interface {
	Commit(context.Context) error
	Rollback(context.Context) error
}

type TransactionManager interface {
	Begin(context.Context) (context.Context, Transaction, error)
}

type ActorRepository interface {
	CreateUser(context.Context, string, domain.Role) error
	CreateRider(context.Context, string, int) error
	CreateRestaurant(context.Context, string, float64, float64) error
	CreateCustomer(context.Context, string) error
}

type ActorInput struct {
	Riders, Restaurants, Customers int
	Lat, Lng                       float64
	RiderCapacity                  int
}

type Actors struct {
	transactions TransactionManager
	repository   ActorRepository
}

func NewActors(transactions TransactionManager, repository ActorRepository) *Actors {
	return &Actors{transactions: transactions, repository: repository}
}

func (s *Actors) Create(ctx context.Context, input ActorInput) (actors []domain.Actor, err error) {
	txCtx, tx, err := s.transactions.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin actor transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			if rollbackErr := tx.Rollback(context.Background()); rollbackErr != nil {
				err = errors.Join(err, fmt.Errorf("rollback actor transaction: %w", rollbackErr))
			}
		}
	}()

	actors = make([]domain.Actor, 0, input.Riders+input.Restaurants+input.Customers)
	create := func(role domain.Role, capacity int) error {
		id, err := domain.NewID()
		if err != nil {
			return fmt.Errorf("generate actor id: %w", err)
		}
		if err := s.repository.CreateUser(txCtx, id, role); err != nil {
			return fmt.Errorf("create %s user: %w", role, err)
		}
		switch role {
		case domain.RoleRider:
			if err := s.repository.CreateRider(txCtx, id, capacity); err != nil {
				return fmt.Errorf("create rider profile: %w", err)
			}
		case domain.RoleRestaurant:
			if err := s.repository.CreateRestaurant(txCtx, id, input.Lat, input.Lng); err != nil {
				return fmt.Errorf("create restaurant profile: %w", err)
			}
		case domain.RoleCustomer:
			if err := s.repository.CreateCustomer(txCtx, id); err != nil {
				return fmt.Errorf("create customer profile: %w", err)
			}
		}
		actors = append(actors, domain.Actor{ID: id, Role: role, Capacity: capacity})
		return nil
	}

	for i := 0; i < input.Riders; i++ {
		if err := create(domain.RoleRider, input.RiderCapacity); err != nil {
			return nil, err
		}
	}
	for i := 0; i < input.Restaurants; i++ {
		if err := create(domain.RoleRestaurant, 0); err != nil {
			return nil, err
		}
	}
	for i := 0; i < input.Customers; i++ {
		if err := create(domain.RoleCustomer, 0); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit actor transaction: %w", err)
	}
	committed = true
	return actors, nil
}
