package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

const offerUUID = "55555555-5555-4555-8555-555555555555"

type dispatchStub struct {
	err        error
	called     bool
	gotCaller  domain.Principal
	gotRider   string
	gotOfferID string
	offers     []domain.Offer
}

func (s *dispatchStub) ListOffers(_ context.Context, caller domain.Principal, riderID string) ([]domain.Offer, error) {
	s.called, s.gotCaller, s.gotRider = true, caller, riderID
	return s.offers, s.err
}

func (s *dispatchStub) Accept(_ context.Context, caller domain.Principal, riderID, offerID string) (domain.Offer, error) {
	s.called, s.gotCaller, s.gotRider, s.gotOfferID = true, caller, riderID, offerID
	return domain.Offer{ID: offerID, OrderID: "order-1", Status: domain.OfferAccepted}, s.err
}

func offerCall(stub *dispatchStub, role domain.Role, method, path string) (int, string) {
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	req := newRequest(method, path, "")
	if role != "" {
		token, _ := auth.SignToken(riderUUID, role)
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := serveRequest(NewRouter(Deps{Auth: auth, Dispatch: stub}), req)
	return rec.Code, rec.Body.String()
}

var offerPaths = map[string][2]string{
	"list":   {http.MethodGet, "/api/riders/" + riderUUID + "/offers"},
	"accept": {http.MethodPost, "/api/riders/" + riderUUID + "/offers/" + offerUUID + "/accept"},
}

func TestOffersAreRiderOnly(t *testing.T) {
	for name, route := range offerPaths {
		t.Run(name, func(t *testing.T) {
			stub := &dispatchStub{}
			if code, _ := offerCall(stub, "", route[0], route[1]); code != http.StatusUnauthorized {
				t.Errorf("no token: got %d", code)
			}
			for _, role := range []domain.Role{domain.RoleCustomer, domain.RoleRestaurant, domain.RoleAdmin} {
				if code, _ := offerCall(stub, role, route[0], route[1]); code != http.StatusForbidden {
					t.Errorf("%s: got %d, want 403", role, code)
				}
			}
			if stub.called {
				t.Fatal("usecase must not run for non-riders")
			}
		})
	}
}

func TestListOffersShapesResponse(t *testing.T) {
	stub := &dispatchStub{offers: []domain.Offer{{ID: offerUUID, OrderID: "order-1", ExpiresAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}}}
	code, body := offerCall(stub, domain.RoleRider, http.MethodGet, offerPaths["list"][1])
	want := `{"offers":[{"offer_id":"` + offerUUID + `","order_id":"order-1","expires_at":"2026-01-02T03:04:05Z"}]}`
	if code != http.StatusOK || strings.TrimSpace(body) != want {
		t.Fatalf("got %d %s", code, body)
	}
	if stub.gotCaller.UserID != riderUUID || stub.gotRider != riderUUID {
		t.Fatalf("usecase got %+v rider=%s", stub.gotCaller, stub.gotRider)
	}
}

func TestListOffersWithNoneReturnsAnEmptyArray(t *testing.T) {
	code, body := offerCall(&dispatchStub{}, domain.RoleRider, http.MethodGet, offerPaths["list"][1])
	if code != http.StatusOK || strings.TrimSpace(body) != `{"offers":[]}` {
		t.Fatalf("got %d %s", code, body)
	}
}

func TestAcceptPassesIdsAndShapesResponse(t *testing.T) {
	stub := &dispatchStub{}
	code, body := offerCall(stub, domain.RoleRider, http.MethodPost, offerPaths["accept"][1])
	if code != http.StatusOK || !strings.Contains(body, `"status":"ACCEPTED"`) || !strings.Contains(body, `"order_id":"order-1"`) {
		t.Fatalf("got %d %s", code, body)
	}
	if stub.gotRider != riderUUID || stub.gotOfferID != offerUUID || stub.gotCaller.Role != domain.RoleRider {
		t.Fatalf("usecase got rider=%s offer=%s caller=%+v", stub.gotRider, stub.gotOfferID, stub.gotCaller)
	}
}

func TestOfferRoutesRejectMalformedIDs(t *testing.T) {
	for _, path := range []string{
		"/api/riders/nope/offers",
		"/api/riders/nope/offers/" + offerUUID + "/accept",
		"/api/riders/" + riderUUID + "/offers/nope/accept",
	} {
		stub := &dispatchStub{}
		method := http.MethodPost
		if strings.HasSuffix(path, "/offers") {
			method = http.MethodGet
		}
		if code, body := offerCall(stub, domain.RoleRider, method, path); code != http.StatusBadRequest || stub.called {
			t.Errorf("%s: got %d %s called=%v", path, code, body, stub.called)
		}
	}
}

func TestOfferUsecaseErrorsMapToHTTP(t *testing.T) {
	tests := map[error]int{
		domain.ErrForbidden: http.StatusForbidden,
		domain.ErrNotFound:  http.StatusNotFound,
		domain.ErrConflict:  http.StatusConflict,
	}
	for kind, want := range tests {
		stub := &dispatchStub{err: domain.NewError(kind, "x")}
		if code, _ := offerCall(stub, domain.RoleRider, http.MethodPost, offerPaths["accept"][1]); code != want {
			t.Errorf("kind %v: got %d, want %d", kind, code, want)
		}
	}
}
