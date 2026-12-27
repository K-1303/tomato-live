package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type LLMToolCall struct {
	ID               string
	Name             string
	Input            json.RawMessage
	ThoughtSignature string
}

type LLMMessage struct {
	Role       string
	Content    string
	ToolCallID string
	ToolName   string
	ToolCalls  []LLMToolCall
}

type LLMTool struct {
	Name        string
	Description string
}

type LLMReply struct {
	Text      string
	ToolCalls []LLMToolCall
}

type LLM interface {
	Chat(ctx context.Context, system string, msgs []LLMMessage, tools []LLMTool) (LLMReply, error)
}

type SupportRepo interface {
	GetOrder(ctx context.Context, id string) (domain.Order, error)
	OrderTimeline(ctx context.Context, orderID string) (domain.Timeline, error)
	RestaurantLocation(ctx context.Context, id string) (lat, lng float64, err error)
}

type SupportAnswer struct {
	OrderID     string
	Status      domain.OrderStatus
	ETASeconds  *int
	Answer      string
	DelayReason *domain.DelayReason
}

type Support struct {
	repo      SupportRepo
	locations LocationRepo
	llm       LLM
}

func NewSupport(repo SupportRepo, locations LocationRepo, llm LLM) *Support {
	return &Support{repo: repo, locations: locations, llm: llm}
}

var errSupportNotFound = domain.NewError(domain.ErrNotFound, "order not found")

func (u *Support) Ask(ctx context.Context, caller domain.Principal, orderID, question string) (SupportAnswer, error) {
	order, err := u.repo.GetOrder(ctx, orderID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && !order.HasParticipant(caller)) {
		return SupportAnswer{}, errSupportNotFound
	}
	if err != nil {
		return SupportAnswer{}, fmt.Errorf("get order for support: %w", err)
	}

	system := "You are Tomato Live support. Answer only from tool results. Never state an order status, ETA, or delay reason that a tool did not return. Keep the answer to two or three sentences."
	tools := []LLMTool{
		{Name: "get_order_status", Description: "Get the checked order's status, paid state, rider assignment, and last status change time."},
		{Name: "get_eta", Description: "Get the checked order's ETA in seconds, or null."},
		{Name: "get_delay_reason", Description: "Get the computed delay reason and minutes in the current state."},
	}
	messages := []LLMMessage{{Role: "user", Content: question}}

	for round := 0; round < 4; round++ {
		reply, err := u.llm.Chat(ctx, system, messages, tools)
		if err != nil {
			log.Printf("support LLM call failed: %v", err)
			return SupportAnswer{}, domain.NewError(domain.ErrDependencyUnavailable, "support is not configured")
		}
		if len(reply.ToolCalls) == 0 {
			if reply.Text == "" {
				return SupportAnswer{}, fmt.Errorf("support model returned no answer")
			}
			answer := reply.Text
			return u.databaseAnswer(ctx, caller, orderID, answer)
		}

		messages = append(messages, LLMMessage{Role: "assistant", ToolCalls: reply.ToolCalls})
		for _, call := range reply.ToolCalls {
			result, err := u.callTool(ctx, order, call.Name)
			if err != nil {
				return SupportAnswer{}, err
			}
			messages = append(messages, LLMMessage{Role: "user", ToolCallID: call.ID, ToolName: call.Name, Content: result})
		}
	}
	return SupportAnswer{}, fmt.Errorf("support tool loop exceeded four rounds")
}

func (u *Support) callTool(ctx context.Context, order domain.Order, name string) (string, error) {
	switch name {
	case "get_order_status":
		timeline, err := u.repo.OrderTimeline(ctx, order.ID)
		if err != nil {
			return "", fmt.Errorf("get support status: %w", err)
		}
		raw, _ := json.Marshal(map[string]any{
			"status":             timeline.Status,
			"paid":               timeline.Paid,
			"rider_assigned":     order.RiderID != "",
			"last_status_change": timeline.StatusSince,
		})
		return string(raw), nil
	case "get_eta":
		eta, err := u.supportETA(ctx, order)
		if err != nil {
			return "", fmt.Errorf("get support ETA: %w", err)
		}
		raw, _ := json.Marshal(map[string]any{"eta_seconds": eta})
		return string(raw), nil
	case "get_delay_reason":
		timeline, err := u.repo.OrderTimeline(ctx, order.ID)
		if err != nil {
			return "", fmt.Errorf("get support delay: %w", err)
		}
		minutes := int(time.Since(timeline.StatusSince) / time.Minute)
		if minutes < 0 {
			minutes = 0
		}
		raw, _ := json.Marshal(map[string]any{
			"delay_reason":             domain.ClassifyDelay(timeline, time.Now()),
			"minutes_in_current_state": minutes,
		})
		return string(raw), nil
	default:
		return "", fmt.Errorf("model requested unknown support tool %q", name)
	}
}

func (u *Support) databaseAnswer(ctx context.Context, caller domain.Principal, orderID, answer string) (SupportAnswer, error) {
	order, err := u.repo.GetOrder(ctx, orderID)
	if err != nil {
		return SupportAnswer{}, fmt.Errorf("reload order for support: %w", err)
	}
	eta, err := u.supportETA(ctx, order)
	if err != nil {
		return SupportAnswer{}, fmt.Errorf("calculate support ETA: %w", err)
	}
	out := SupportAnswer{OrderID: order.ID, Status: order.Status, ETASeconds: eta, Answer: answer}
	if caller.Role == domain.RoleAdmin {
		timeline, err := u.repo.OrderTimeline(ctx, order.ID)
		if err != nil {
			return SupportAnswer{}, fmt.Errorf("calculate support delay: %w", err)
		}
		reason := domain.ClassifyDelay(timeline, time.Now())
		out.DelayReason = &reason
	}
	return out, nil
}

func (u *Support) supportETA(ctx context.Context, order domain.Order) (*int, error) {
	if order.RiderID == "" || (order.Status != domain.OrderReady && order.Status != domain.OrderPickedUp) {
		return nil, nil
	}
	rider, ok, err := u.locations.Position(ctx, order.RiderID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	lat, lng, err := u.repo.RestaurantLocation(ctx, order.RestaurantID)
	if err != nil {
		return nil, err
	}
	seconds := domain.ETASeconds(rider, domain.Point{Lat: lat, Lng: lng},
		domain.Point{Lat: order.DropLat, Lng: order.DropLng}, order.Status == domain.OrderPickedUp)
	return &seconds, nil
}
