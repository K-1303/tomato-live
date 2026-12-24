package handlers

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tomato-live/backend/internal/domain"
)

// Redis GEO cannot store latitudes beyond this.
const maxGeoLat = 85.05112878

type LocationsUsecase interface {
	Ping(ctx context.Context, caller domain.Principal, riderID string, lat, lng float64) error
}

type ridersHandler struct{ locations LocationsUsecase }

type locationRequest struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

func (h ridersHandler) location(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !domain.IsUUID(id) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "rider id must be a UUID")
		return
	}
	var req locationRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	switch {
	case req.Lat == nil || req.Lng == nil:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "lat and lng are required")
		return
	case *req.Lat < -maxGeoLat || *req.Lat > maxGeoLat:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "lat must be between -85.05 and 85.05")
		return
	case *req.Lng < -180 || *req.Lng > 180:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "lng must be between -180 and 180")
		return
	}
	caller, _ := PrincipalFrom(r.Context())
	if err := h.locations.Ping(r.Context(), caller, strings.ToLower(id), *req.Lat, *req.Lng); err != nil {
		writeUseCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
