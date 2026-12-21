package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
)

type testTransaction struct {
	committed  bool
	rolledBack bool
}

func (tx *testTransaction) Commit(context.Context) error {
	tx.committed = true
	return nil
}

func (tx *testTransaction) Rollback(context.Context) error {
	tx.rolledBack = true
	return nil
}

type testTransactions struct {
	tx *testTransaction
}

func (manager testTransactions) Begin(ctx context.Context) (context.Context, Transaction, error) {
	return ctx, manager.tx, nil
}

type testActorRepository struct {
	users int
	fail  bool
}

func (repo *testActorRepository) CreateUser(context.Context, string, domain.Role) error {
	repo.users++
	if repo.fail {
		return errors.New("insert failed")
	}
	return nil
}

func (*testActorRepository) CreateRider(context.Context, string, int) error { return nil }
func (*testActorRepository) CreateRestaurant(context.Context, string, float64, float64) error {
	return nil
}
func (*testActorRepository) CreateCustomer(context.Context, string) error { return nil }

func TestActorsCreateCommitsAllRequestedRoles(t *testing.T) {
	tx := &testTransaction{}
	repo := &testActorRepository{}
	service := NewActors(testTransactions{tx: tx}, repo)

	actors, err := service.Create(context.Background(), ActorInput{
		Riders: 2, Restaurants: 1, Customers: 1, Lat: 37, Lng: -122, RiderCapacity: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(actors) != 4 || repo.users != 4 || !tx.committed {
		t.Fatalf("got %d actors, %d users, committed=%t", len(actors), repo.users, tx.committed)
	}
	if tx.rolledBack {
		t.Fatal("committed transaction should not be rolled back")
	}
}

func TestActorsCreateDoesNotCommitAfterRepositoryError(t *testing.T) {
	tx := &testTransaction{}
	service := NewActors(testTransactions{tx: tx}, &testActorRepository{fail: true})

	if _, err := service.Create(context.Background(), ActorInput{
		Riders: 1, RiderCapacity: 1,
	}); err == nil {
		t.Fatal("expected repository error")
	}
	if tx.committed || !tx.rolledBack {
		t.Fatalf("expected rollback without commit: committed=%t rolledBack=%t", tx.committed, tx.rolledBack)
	}
}
