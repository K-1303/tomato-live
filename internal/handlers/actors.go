package handlers

import (
	"context"
	"net/http"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

// ActorsUsecase is the part of usecase.Actors the handler uses.
type ActorsUsecase interface {
	Create(ctx context.Context, in usecase.CreateActorsInput) ([]usecase.CreatedActor, error)
}

type actorsHandler struct{ uc ActorsUsecase }

// Request/response types live next to the handler; usecases never see JSON.
// Pointers tell "missing" apart from 0.
type createActorsRequest struct {
	Riders        *int `json:"riders"`
	Restaurants   *int `json:"restaurants"`
	Customers     *int `json:"customers"`
	RiderCapacity *int `json:"rider_capacity"`
	Near          *struct {
		Lat *float64 `json:"lat"`
		Lng *float64 `json:"lng"`
	} `json:"near"`
}

type actorToken struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type riderToken struct {
	actorToken
	Capacity int `json:"capacity"`
}

type createActorsResponse struct {
	Riders      []riderToken `json:"riders"`
	Restaurants []actorToken `json:"restaurants"`
	Customers   []actorToken `json:"customers"`
}

// validate checks the shape and ranges of the request and converts it to usecase input.
func (r createActorsRequest) validate() (usecase.CreateActorsInput, error) {
	if r.Riders == nil || r.Restaurants == nil || r.Customers == nil || r.RiderCapacity == nil ||
		r.Near == nil || r.Near.Lat == nil || r.Near.Lng == nil {
		return usecase.CreateActorsInput{}, domain.NewError(domain.ErrInvalid,
			"riders, restaurants, customers, near.lat, near.lng and rider_capacity are required")
	}
	in := usecase.CreateActorsInput{
		Riders: *r.Riders, Restaurants: *r.Restaurants, Customers: *r.Customers,
		RiderCapacity: *r.RiderCapacity, Lat: *r.Near.Lat, Lng: *r.Near.Lng,
	}
	switch {
	case in.Riders < 0 || in.Riders > 500 || in.Restaurants < 0 || in.Restaurants > 500 || in.Customers < 0 || in.Customers > 500:
		return in, domain.NewError(domain.ErrInvalid, "riders, restaurants and customers must each be between 0 and 500")
	case in.Riders+in.Restaurants+in.Customers == 0:
		return in, domain.NewError(domain.ErrInvalid, "at least one actor is required")
	case in.RiderCapacity < 1 || in.RiderCapacity > 100:
		return in, domain.NewError(domain.ErrInvalid, "rider_capacity must be between 1 and 100")
	case in.Lat < -90 || in.Lat > 90 || in.Lng < -180 || in.Lng > 180:
		return in, domain.NewError(domain.ErrInvalid, "near coordinates are out of range")
	}
	return in, nil
}

// create is the pattern every handler follows: decode → validate → usecase → respond.
func (h actorsHandler) create(w http.ResponseWriter, r *http.Request) {
	var req createActorsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	input, err := req.validate()
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	actors, err := h.uc.Create(r.Context(), input)
	if err != nil {
		writeUseCaseError(w, err)
		return
	}
	resp := createActorsResponse{Riders: []riderToken{}, Restaurants: []actorToken{}, Customers: []actorToken{}}
	for _, a := range actors {
		switch a.Role {
		case domain.RoleRider:
			resp.Riders = append(resp.Riders, riderToken{actorToken{a.ID, a.Token}, a.Capacity})
		case domain.RoleRestaurant:
			resp.Restaurants = append(resp.Restaurants, actorToken{a.ID, a.Token})
		case domain.RoleCustomer:
			resp.Customers = append(resp.Customers, actorToken{a.ID, a.Token})
		}
	}
	writeJSON(w, http.StatusCreated, resp)
}
