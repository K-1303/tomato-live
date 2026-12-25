package usecase

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type supportFakeRepo struct {
	order domain.Order
	other domain.Order
}

func (r *supportFakeRepo) GetOrder(_ context.Context, id string) (domain.Order, error) {
	if id == r.order.ID {
		return r.order, nil
	}
	if r.other.ID != "" && id == r.other.ID {
		return r.other, nil
	}
	return domain.Order{}, domain.ErrNotFound
}
func (r *supportFakeRepo) OrderTimeline(context.Context, string) (domain.Timeline, error) {
	return domain.Timeline{Status: r.order.Status, Paid: r.order.Paid, CreatedAt: time.Now().Add(-time.Hour), StatusSince: time.Now().Add(-time.Hour)}, nil
}
func (r *supportFakeRepo) RestaurantLocation(context.Context, string) (float64, float64, error) {
	return 12.9716, 77.5946, nil
}

type supportFakeLocations struct{}

func (supportFakeLocations) SavePing(context.Context, string, float64, float64, time.Time) error {
	return nil
}
func (supportFakeLocations) NearestOnline(context.Context, float64, float64, float64, int, time.Time) ([]domain.NearbyRider, error) {
	return nil, nil
}
func (supportFakeLocations) Position(context.Context, string) (domain.Point, bool, error) {
	return domain.Point{}, false, nil
}

type supportFakeLLM struct {
	replies []LLMReply
	calls   int
}

func (l *supportFakeLLM) Chat(context.Context, string, []LLMMessage, []LLMTool) (LLMReply, error) {
	if l.calls >= len(l.replies) {
		return LLMReply{Text: "Your order is DELIVERED."}, nil
	}
	r := l.replies[l.calls]
	l.calls++
	return r, nil
}

type supportLoopLLM struct{ calls int }

func (l *supportLoopLLM) Chat(context.Context, string, []LLMMessage, []LLMTool) (LLMReply, error) {
	l.calls++
	return LLMReply{ToolCalls: []LLMToolCall{{ID: "1", Name: "get_order_status", Input: json.RawMessage(`{}`)}}}, nil
}

func TestSupportUsesDatabaseStatusNotModelText(t *testing.T) {
	order := domain.Order{ID: "22222222-2222-4222-8222-222222222222", CustomerID: "customer", Status: domain.OrderReady}
	llm := &supportFakeLLM{replies: []LLMReply{{Text: "Your order is DELIVERED."}}}
	u := NewSupport(&supportFakeRepo{order: order}, supportFakeLocations{}, llm)
	got, err := u.Ask(context.Background(), domain.Principal{UserID: "customer", Role: domain.RoleCustomer}, order.ID, "where is my order?")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.OrderReady {
		t.Fatalf("got status %s", got.Status)
	}
}

func TestSupportToolLoopAndOwnership(t *testing.T) {
	order := domain.Order{ID: "22222222-2222-4222-8222-222222222222", CustomerID: "customer", Status: domain.OrderReady}
	llm := &supportLoopLLM{}
	u := NewSupport(&supportFakeRepo{order: order}, supportFakeLocations{}, llm)
	got, err := u.Ask(context.Background(), domain.Principal{UserID: "customer", Role: domain.RoleCustomer}, order.ID, "where is it?")
	if err == nil {
		t.Fatal("expected loop limit error")
	}
	if got.Status != "" {
		t.Fatal("unexpected answer after loop limit")
	}

	before := llm.calls
	_, err = u.Ask(context.Background(), domain.Principal{UserID: "other", Role: domain.RoleCustomer}, order.ID, "show X")
	if err == nil {
		t.Fatal("expected 404 for another customer")
	}
	if llm.calls != before {
		t.Fatalf("LLM called after ownership check: %d -> %d", before, llm.calls)
	}
}
