package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

const heartbeatEvery = 15 * time.Second // keeps proxies from closing an idle stream

type TrackingUsecase interface {
	Subscribe(ctx context.Context, caller domain.Principal, orderID string) (domain.TrackUpdate, <-chan domain.TrackUpdate, error)
}

type trackHandler struct {
	uc        TrackingUsecase
	heartbeat time.Duration
}

type trackJSON struct {
	Status     string     `json:"status"`
	RiderID    *string    `json:"rider_id"`
	Location   *pointJSON `json:"location"`
	ETASeconds *int       `json:"eta_seconds"`
}

type pointJSON struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func toTrackJSON(u domain.TrackUpdate) trackJSON {
	out := trackJSON{Status: string(u.Status), ETASeconds: u.ETASeconds}
	if u.RiderID != "" {
		out.RiderID = &u.RiderID
	}
	if u.Rider != nil {
		out.Location = &pointJSON{u.Rider.Lat, u.Rider.Lng}
	}
	return out
}

// track streams Server-Sent Events: "snapshot" first, then "status" and "location" updates,
// and "end" once the order is delivered or cancelled.
func (h trackHandler) track(w http.ResponseWriter, r *http.Request) {
	id, ok := orderID(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Streaming is not supported")
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	snapshot, updates, err := h.uc.Subscribe(r.Context(), caller, id)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(event string, data any) bool {
		raw, err := json.Marshal(data)
		if err == nil {
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
		}
		if err != nil {
			log.Printf("track %s: write: %v", id, err)
			return false
		}
		flusher.Flush()
		return true
	}
	if !send(snapshot.Type, toTrackJSON(snapshot)) {
		return
	}

	tick := time.NewTicker(h.heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case u, ok := <-updates:
			if !ok {
				if r.Context().Err() == nil {
					send("end", struct{}{})
				}
				return
			}
			if !send(u.Type, toTrackJSON(u)) {
				return
			}
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
