package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tomato-live/backend/internal/domain"
)

type DispatchUsecase interface {
	ListOffers(ctx context.Context, caller domain.Principal, riderID string) ([]domain.Offer, error)
	Accept(ctx context.Context, caller domain.Principal, riderID, offerID string) (domain.Offer, error)
}

type offersHandler struct{ uc DispatchUsecase }

type offerJSON struct {
	OfferID   string `json:"offer_id"`
	OrderID   string `json:"order_id"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

func (h offersHandler) list(w http.ResponseWriter, r *http.Request) {
	riderID := chi.URLParam(r, "id")
	if !domain.IsUUID(riderID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "rider id must be a UUID")
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	offers, err := h.uc.ListOffers(r.Context(), caller, strings.ToLower(riderID))
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	out := make([]offerJSON, len(offers))
	for i, o := range offers {
		out[i] = offerJSON{OfferID: o.ID, OrderID: o.OrderID, ExpiresAt: o.ExpiresAt.UTC().Format(time.RFC3339)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"offers": out})
}

func (h offersHandler) accept(w http.ResponseWriter, r *http.Request) {
	riderID, offerID := chi.URLParam(r, "id"), chi.URLParam(r, "offerId")
	if !domain.IsUUID(riderID) || !domain.IsUUID(offerID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "rider id and offer id must be UUIDs")
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	offer, err := h.uc.Accept(r.Context(), caller, strings.ToLower(riderID), strings.ToLower(offerID))
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"offer_id": offer.ID, "order_id": offer.OrderID, "status": string(offer.Status)})
}
