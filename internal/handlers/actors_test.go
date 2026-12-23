package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type actorsStub struct {
	got    usecase.CreateActorsInput
	called bool
	actors []usecase.CreatedActor
	err    error
}

func (s *actorsStub) Create(_ context.Context, in usecase.CreateActorsInput) ([]usecase.CreatedActor, error) {
	s.called, s.got = true, in
	return s.actors, s.err
}

const validActorsBody = `{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.9,"lng":77.6},"rider_capacity":2}`

func TestEvalRouteIsOffUnlessEnabled(t *testing.T) {
	rec := do(NewRouter(Deps{Actors: &actorsStub{}}), http.MethodPost, "/api/eval/actors", validActorsBody)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("got %d, want 404", rec.Code)
	}
}

func TestCreateActorsRejectsBadInputWithoutCallingUsecase(t *testing.T) {
	bodies := map[string]string{
		"not json":         `{`,
		"trailing json":    validActorsBody + `{}`,
		"unknown field":    `{"riders":1,"restaurants":1,"customers":1,"near":{"lat":0,"lng":0},"rider_capacity":2,"x":1}`,
		"missing field":    `{"riders":1,"restaurants":1,"customers":1,"rider_capacity":2}`,
		"too many riders":  `{"riders":501,"restaurants":0,"customers":0,"near":{"lat":0,"lng":0},"rider_capacity":2}`,
		"no actors":        `{"riders":0,"restaurants":0,"customers":0,"near":{"lat":0,"lng":0},"rider_capacity":2}`,
		"zero capacity":    `{"riders":1,"restaurants":0,"customers":0,"near":{"lat":0,"lng":0},"rider_capacity":0}`,
		"latitude too big": `{"riders":1,"restaurants":0,"customers":0,"near":{"lat":91,"lng":0},"rider_capacity":1}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			stub := &actorsStub{}
			rec := do(NewRouter(Deps{Actors: stub, EvalEnabled: true}), http.MethodPost, "/api/eval/actors", body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"INVALID_REQUEST"`) {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
			if stub.called {
				t.Fatal("usecase must not be called for invalid input")
			}
		})
	}
}

func TestCreateActorsPassesInputAndShapesResponse(t *testing.T) {
	stub := &actorsStub{actors: []usecase.CreatedActor{
		{Actor: domain.Actor{ID: "r1", Role: domain.RoleRider, Capacity: 2}, Token: "t-rider"},
		{Actor: domain.Actor{ID: "s1", Role: domain.RoleRestaurant}, Token: "t-rest"},
		{Actor: domain.Actor{ID: "c1", Role: domain.RoleCustomer}, Token: "t-cust"},
	}}
	rec := do(NewRouter(Deps{Actors: stub, EvalEnabled: true}), http.MethodPost, "/api/eval/actors", validActorsBody)

	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}
	if stub.got.Riders != 1 || stub.got.RiderCapacity != 2 || stub.got.Lat != 12.9 || stub.got.Lng != 77.6 {
		t.Fatalf("usecase got unexpected input: %+v", stub.got)
	}
	// The response shape is part of the public test contract; check the raw JSON.
	var got map[string][]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if r := got["riders"][0]; r["id"] != "r1" || r["token"] != "t-rider" || r["capacity"] != float64(2) {
		t.Fatalf("bad rider: %v", r)
	}
	if got["restaurants"][0]["token"] != "t-rest" || got["customers"][0]["id"] != "c1" {
		t.Fatalf("bad response: %s", rec.Body)
	}
}

func TestUsecaseErrorsMapToHTTP(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{domain.NewError(domain.ErrConflict, "already exists"), http.StatusConflict, "CONFLICT"},
		{domain.NewError(domain.ErrNotFound, "no such order"), http.StatusNotFound, "NOT_FOUND"},
		{errors.New("pq: secret connection string"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, tc := range tests {
		rec := do(NewRouter(Deps{Actors: &actorsStub{err: tc.err}, EvalEnabled: true}), http.MethodPost, "/api/eval/actors", validActorsBody)
		if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), `"code":"`+tc.wantCode+`"`) {
			t.Fatalf("%v: got %d %s", tc.err, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("internal error text leaked: %s", rec.Body)
		}
	}
}
