package usecase

import (
	"context"
	"fmt"

	"github.com/tomato-live/backend/internal/domain"
)

// ActorRepo is what the Actors usecase needs from storage (implemented by repo/postgres).
type ActorRepo interface {
	CreateUser(ctx context.Context, id string, role domain.Role) error
	CreateRider(ctx context.Context, id string, capacity int) error
	CreateRestaurant(ctx context.Context, id string, lat, lng float64) error
	CreateCustomer(ctx context.Context, id string) error
}

type CreateActorsInput struct {
	Riders, Restaurants, Customers int
	Lat, Lng                       float64 // restaurant location
	RiderCapacity                  int
}

// CreatedActor is an actor plus a ready-to-use login token.
type CreatedActor struct {
	domain.Actor
	Token string
}

type Actors struct {
	tx   Tx
	repo ActorRepo
	auth *Auth
}

func NewActors(tx Tx, repo ActorRepo, auth *Auth) *Actors {
	return &Actors{tx: tx, repo: repo, auth: auth}
}

// Create makes the requested users in one transaction (all or nothing) and
// signs a token for each. Used by the evaluation test hook.
func (u *Actors) Create(ctx context.Context, in CreateActorsInput) ([]CreatedActor, error) {
	actors := make([]CreatedActor, 0, in.Riders+in.Restaurants+in.Customers)
	err := u.tx.Do(ctx, func(ctx context.Context) error {
		add := func(role domain.Role, capacity int) error {
			id, err := domain.NewID()
			if err != nil {
				return fmt.Errorf("generate id: %w", err)
			}
			if err := u.repo.CreateUser(ctx, id, role); err != nil {
				return fmt.Errorf("create %s user: %w", role, err)
			}
			switch role {
			case domain.RoleRider:
				err = u.repo.CreateRider(ctx, id, capacity)
			case domain.RoleRestaurant:
				err = u.repo.CreateRestaurant(ctx, id, in.Lat, in.Lng)
			case domain.RoleCustomer:
				err = u.repo.CreateCustomer(ctx, id)
			}
			if err != nil {
				return fmt.Errorf("create %s profile: %w", role, err)
			}
			token, err := u.auth.SignToken(id, role)
			if err != nil {
				return fmt.Errorf("sign %s token: %w", role, err)
			}
			actors = append(actors, CreatedActor{Actor: domain.Actor{ID: id, Role: role, Capacity: capacity}, Token: token})
			return nil
		}
		for range in.Riders {
			if err := add(domain.RoleRider, in.RiderCapacity); err != nil {
				return err
			}
		}
		for range in.Restaurants {
			if err := add(domain.RoleRestaurant, 0); err != nil {
				return err
			}
		}
		for range in.Customers {
			if err := add(domain.RoleCustomer, 0); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return actors, nil
}
