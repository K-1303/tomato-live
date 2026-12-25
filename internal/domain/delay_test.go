package domain

import (
	"testing"
	"time"
)

func TestClassifyDelay(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	paidAt := now.Add(-5*time.Minute - time.Second)
	assignedAt := now.Add(-15*time.Minute - time.Second)
	statusAt := now.Add(-20 * time.Minute)
	tests := []struct {
		name     string
		timeline Timeline
		want     DelayReason
	}{
		{"delivered", Timeline{Status: OrderDelivered, StatusSince: statusAt}, DelayNone},
		{"cancelled", Timeline{Status: OrderCancelled, StatusSince: statusAt}, DelayNone},
		{"placed unpaid just under", Timeline{Status: OrderPlaced, CreatedAt: now.Add(-2*time.Minute + time.Second), StatusSince: now}, DelayNone},
		{"placed unpaid just over", Timeline{Status: OrderPlaced, CreatedAt: now.Add(-2*time.Minute - time.Second), StatusSince: now}, DelayAwaitingPayment},
		{"placed paid just under", Timeline{Status: OrderPlaced, Paid: true, PaidAt: timePtr(now.Add(-5*time.Minute + time.Second)), StatusSince: now}, DelayNone},
		{"placed paid just over", Timeline{Status: OrderPlaced, Paid: true, PaidAt: &paidAt, StatusSince: now}, DelayRestaurantSlow},
		{"accepted just under", Timeline{Status: OrderAccepted, StatusSince: now.Add(-20*time.Minute + time.Second)}, DelayNone},
		{"accepted just over", Timeline{Status: OrderAccepted, StatusSince: now.Add(-20*time.Minute - time.Second)}, DelayRestaurantSlow},
		{"ready no rider just under", Timeline{Status: OrderReady, StatusSince: now.Add(-2*time.Minute + time.Second)}, DelayNone},
		{"ready no rider just over", Timeline{Status: OrderReady, StatusSince: now.Add(-2*time.Minute - time.Second)}, DelayNoRiderAvailable},
		{"ready rider just under", Timeline{Status: OrderReady, AssignedAt: timePtr(now.Add(-15*time.Minute + time.Second)), StatusSince: now}, DelayNone},
		{"ready rider just over", Timeline{Status: OrderReady, AssignedAt: &assignedAt, StatusSince: now.Add(-16 * time.Minute)}, DelayDeliverySlow},
		{"picked up just under", Timeline{Status: OrderPickedUp, StatusSince: now.Add(-30*time.Minute + time.Second)}, DelayNone},
		{"picked up just over", Timeline{Status: OrderPickedUp, StatusSince: now.Add(-30*time.Minute - time.Second)}, DelayDeliverySlow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyDelay(tt.timeline, now); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func timePtr(v time.Time) *time.Time { return &v }
