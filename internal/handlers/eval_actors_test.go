package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type staticActorCreator []domain.Actor

func (actors staticActorCreator) Create(context.Context, usecase.ActorInput) ([]domain.Actor, error) {
	return actors, nil
}

func TestEvalActorsRejectsDisabledAndInvalidRequests(t *testing.T) {
	tests := []struct {
		name       string
		handler    *EvalActors
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "disabled",
			handler:    NewEvalActors(nil, nil, false),
			body:       `{}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "NOT_FOUND",
		},
		{
			name:       "missing fields",
			handler:    NewEvalActors(nil, nil, true),
			body:       `{"riders":1}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
		{
			name:       "trailing JSON",
			handler:    NewEvalActors(nil, nil, true),
			body:       `{"riders":1,"restaurants":0,"customers":0,"near":{"lat":0,"lng":0},"rider_capacity":2} {}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_REQUEST",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/eval/actors", strings.NewReader(test.body))
			test.handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("got status %d, want %d", response.Code, test.wantStatus)
			}
			if !strings.Contains(response.Body.String(), `"error":{"code":"`+test.wantCode+`"`) {
				t.Fatalf("unexpected error body: %s", response.Body.String())
			}
		})
	}
}

func TestEvalActorsResponseMatchesFixtureContract(t *testing.T) {
	secret := []byte(strings.Repeat("x", 32))
	handler := NewEvalActors(staticActorCreator{
		{ID: "rider-id", Role: domain.RoleRider, Capacity: 2},
		{ID: "restaurant-id", Role: domain.RoleRestaurant},
		{ID: "customer-id", Role: domain.RoleCustomer},
	}, secret, true)
	body := `{"riders":1,"restaurants":1,"customers":1,"near":{"lat":0,"lng":0},"rider_capacity":2}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/eval/actors", strings.NewReader(body)))

	if response.Code != http.StatusCreated {
		t.Fatalf("got status %d, want %d: %s", response.Code, http.StatusCreated, response.Body.String())
	}
	var result evalActorsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Riders) != 1 || len(result.Restaurants) != 1 || len(result.Customers) != 1 {
		t.Fatalf("unexpected actor response: %+v", result)
	}
	if result.Riders[0].ID != "rider-id" || result.Riders[0].Capacity != 2 ||
		result.Restaurants[0].ID != "restaurant-id" || result.Customers[0].ID != "customer-id" {
		t.Fatalf("response does not match fixture contract: %+v", result)
	}
	if token, err := jwt.Parse(result.Riders[0].Token, func(*jwt.Token) (any, error) {
		return secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(time.Now)); err != nil || !token.Valid {
		t.Fatalf("rider token is invalid: %v", err)
	}
}
