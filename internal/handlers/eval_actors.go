package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type ActorCreator interface {
	Create(context.Context, usecase.ActorInput) ([]domain.Actor, error)
}

type EvalActors struct {
	service ActorCreator
	secret  []byte
	enabled bool
}

func NewEvalActors(service ActorCreator, secret []byte, enabled bool) *EvalActors {
	return &EvalActors{service: service, secret: secret, enabled: enabled}
}

type evalActorsRequest struct {
	Riders        *int             `json:"riders"`
	Restaurants   *int             `json:"restaurants"`
	Customers     *int             `json:"customers"`
	Near          *evalCoordinates `json:"near"`
	RiderCapacity *int             `json:"rider_capacity"`
}

type evalCoordinates struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

type evalActorsResponse struct {
	Riders      []riderResponse `json:"riders"`
	Restaurants []actorResponse `json:"restaurants"`
	Customers   []actorResponse `json:"customers"`
}

type actorResponse struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type riderResponse struct {
	ID       string `json:"id"`
	Token    string `json:"token"`
	Capacity int    `json:"capacity"`
}

func (h *EvalActors) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.enabled {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "The evaluation fixture endpoint is disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request evalActorsRequest
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "Request body must be valid JSON")
		return
	}
	if err := ensureJSONEOF(decoder); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "Request body must contain one JSON object")
		return
	}
	input, err := validateEvalActorsRequest(request)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	actors, err := h.service.Create(r.Context(), input)
	if err != nil {
		log.Printf("create evaluation actors: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Could not create evaluation actors")
		return
	}
	response := evalActorsResponse{
		Riders:      make([]riderResponse, 0, input.Riders),
		Restaurants: make([]actorResponse, 0, input.Restaurants),
		Customers:   make([]actorResponse, 0, input.Customers),
	}
	for _, actor := range actors {
		token, err := SignToken(actor.ID, actor.Role, h.secret, time.Now())
		if err != nil {
			log.Printf("sign evaluation actor token: %v", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Could not create evaluation actor token")
			return
		}
		switch actor.Role {
		case domain.RoleRider:
			response.Riders = append(response.Riders, riderResponse{ID: actor.ID, Token: token, Capacity: actor.Capacity})
		case domain.RoleRestaurant:
			response.Restaurants = append(response.Restaurants, actorResponse{ID: actor.ID, Token: token})
		case domain.RoleCustomer:
			response.Customers = append(response.Customers, actorResponse{ID: actor.ID, Token: token})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(response)
}

func validateEvalActorsRequest(request evalActorsRequest) (usecase.ActorInput, error) {
	if request.Riders == nil || request.Restaurants == nil || request.Customers == nil ||
		request.Near == nil || request.Near.Lat == nil || request.Near.Lng == nil ||
		request.RiderCapacity == nil {
		return usecase.ActorInput{}, errors.New("all actor counts, near coordinates, and rider_capacity are required")
	}
	input := usecase.ActorInput{
		Riders:        *request.Riders,
		Restaurants:   *request.Restaurants,
		Customers:     *request.Customers,
		Lat:           *request.Near.Lat,
		Lng:           *request.Near.Lng,
		RiderCapacity: *request.RiderCapacity,
	}
	if input.Riders < 0 || input.Riders > 500 ||
		input.Restaurants < 0 || input.Restaurants > 500 ||
		input.Customers < 0 || input.Customers > 500 {
		return usecase.ActorInput{}, errors.New("actor counts must be between 0 and 500")
	}
	if input.Riders+input.Restaurants+input.Customers == 0 {
		return usecase.ActorInput{}, errors.New("at least one actor is required")
	}
	if input.RiderCapacity < 1 || input.RiderCapacity > 100 {
		return usecase.ActorInput{}, errors.New("rider_capacity must be between 1 and 100")
	}
	if input.Lat < -90 || input.Lat > 90 || input.Lng < -180 || input.Lng > 180 {
		return usecase.ActorInput{}, errors.New("near coordinates are out of range")
	}
	return input, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}
