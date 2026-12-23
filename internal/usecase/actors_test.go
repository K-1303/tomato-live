package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
)

// fakeTx runs fn directly and records whether it "committed".
type fakeTx struct{ committed bool }

func (f *fakeTx) Do(ctx context.Context, fn func(context.Context) error) error {
	if err := fn(ctx); err != nil {
		return err
	}
	f.committed = true
	return nil
}

type fakeActorRepo struct {
	users, riders, restaurants, customers int
	failOnUser                            int // fail the Nth CreateUser call (1-based); 0 = never
}

func (r *fakeActorRepo) CreateUser(context.Context, string, domain.Role) error {
	r.users++
	if r.users == r.failOnUser {
		return errors.New("insert failed")
	}
	return nil
}
func (r *fakeActorRepo) CreateRider(context.Context, string, int) error { r.riders++; return nil }
func (r *fakeActorRepo) CreateRestaurant(context.Context, string, float64, float64) error {
	r.restaurants++
	return nil
}
func (r *fakeActorRepo) CreateCustomer(context.Context, string) error { r.customers++; return nil }

func testAuth() *Auth { return NewAuth([]byte(strings.Repeat("x", 32))) }

func TestActorsCreateMakesEveryRoleAndSignsTokens(t *testing.T) {
	tx, repo, auth := &fakeTx{}, &fakeActorRepo{}, testAuth()

	actors, err := NewActors(tx, repo, auth).Create(context.Background(), CreateActorsInput{
		Riders: 2, Restaurants: 1, Customers: 3, RiderCapacity: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(actors) != 6 || repo.users != 6 || repo.riders != 2 || repo.restaurants != 1 || repo.customers != 3 {
		t.Fatalf("unexpected counts: actors=%d repo=%+v", len(actors), repo)
	}
	if !tx.committed {
		t.Fatal("expected the transaction to commit")
	}
	for _, a := range actors {
		p, err := auth.Verify(a.Token)
		if err != nil || p.UserID != a.ID || p.Role != a.Role {
			t.Fatalf("token for %s does not verify to the actor: %+v, %v", a.ID, p, err)
		}
	}
	if actors[0].Role != domain.RoleRider || actors[0].Capacity != 2 {
		t.Fatalf("unexpected first actor: %+v", actors[0])
	}
}

func TestActorsCreateReturnsErrorAndNoActorsWhenRepoFails(t *testing.T) {
	tx := &fakeTx{}
	actors, err := NewActors(tx, &fakeActorRepo{failOnUser: 2}, testAuth()).Create(context.Background(), CreateActorsInput{
		Riders: 3, RiderCapacity: 1,
	})
	if err == nil || actors != nil {
		t.Fatalf("expected an error and no actors, got %v, %v", actors, err)
	}
	if tx.committed {
		t.Fatal("must not commit after a failure")
	}
}
