package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type locationsStub struct {
	err       error
	called    bool
	gotCaller domain.Principal
	gotID     string
	gotLat    float64
	gotLng    float64
}

func (s *locationsStub) Ping(_ context.Context, caller domain.Principal, id string, lat, lng float64) error {
	s.called, s.gotCaller, s.gotID, s.gotLat, s.gotLng = true, caller, id, lat, lng
	return s.err
}

const riderUUID = "44444444-4444-4444-8444-444444444444"

type riderEnv struct {
	router http.Handler
	stub   *locationsStub
	auth   *usecase.Auth
}

func newRiderEnv(stub *locationsStub) riderEnv {
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	return riderEnv{NewRouter(Deps{Auth: auth, Locations: stub}), stub, auth}
}

func (e riderEnv) ping(role domain.Role, path, body string) (int, string) {
	req := newRequest(http.MethodPost, path, body)
	if role != "" {
		token, _ := e.auth.SignToken(riderUUID, role)
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := serveRequest(e.router, req)
	return rec.Code, rec.Body.String()
}

func TestLocationIsRiderOnly(t *testing.T) {
	e := newRiderEnv(&locationsStub{})
	path := "/api/riders/" + riderUUID + "/location"
	if code, _ := e.ping("", path, `{"lat":1,"lng":1}`); code != http.StatusUnauthorized {
		t.Errorf("no token: got %d", code)
	}
	for _, role := range []domain.Role{domain.RoleCustomer, domain.RoleRestaurant, domain.RoleAdmin} {
		if code, _ := e.ping(role, path, `{"lat":1,"lng":1}`); code != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", role, code)
		}
	}
	if e.stub.called {
		t.Fatal("usecase must not run for non-riders")
	}
}

func TestLocationPassesCallerAndPosition(t *testing.T) {
	e := newRiderEnv(&locationsStub{})
	code, body := e.ping(domain.RoleRider, "/api/riders/"+strings.ToUpper(riderUUID)+"/location", `{"lat":12.97,"lng":77.59}`)

	if code != http.StatusOK || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("got %d %s", code, body)
	}
	s := e.stub
	if s.gotCaller.UserID != riderUUID || s.gotCaller.Role != domain.RoleRider || s.gotID != riderUUID || s.gotLat != 12.97 || s.gotLng != 77.59 {
		t.Fatalf("usecase got %+v id=%s lat=%v lng=%v", s.gotCaller, s.gotID, s.gotLat, s.gotLng)
	}
}

func TestLocationAcceptsZeroAndEdgeCoordinates(t *testing.T) {
	for _, body := range []string{`{"lat":0,"lng":0}`, `{"lat":85.05,"lng":180}`, `{"lat":-85.05,"lng":-180}`} {
		e := newRiderEnv(&locationsStub{})
		if code, resp := e.ping(domain.RoleRider, "/api/riders/"+riderUUID+"/location", body); code != http.StatusOK {
			t.Errorf("%s: got %d %s", body, code, resp)
		}
	}
}

func TestLocationRejectsBadInputBeforeTheUsecase(t *testing.T) {
	bodies := map[string]string{
		"missing lat":        `{"lng":1}`,
		"missing lng":        `{"lat":1}`,
		"empty":              `{}`,
		"lat beyond redis":   `{"lat":85.06,"lng":1}`,
		"lat at the pole":    `{"lat":90,"lng":1}`,
		"lat below range":    `{"lat":-86,"lng":1}`,
		"lng too big":        `{"lat":1,"lng":181}`,
		"lng too small":      `{"lat":1,"lng":-181}`,
		"string coordinates": `{"lat":"1","lng":"1"}`,
		"unknown field":      `{"lat":1,"lng":1,"speed":9}`,
		"malformed":          `{`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			e := newRiderEnv(&locationsStub{})
			code, resp := e.ping(domain.RoleRider, "/api/riders/"+riderUUID+"/location", body)
			if code != http.StatusBadRequest || !strings.Contains(resp, `"code":"INVALID_REQUEST"`) || e.stub.called {
				t.Fatalf("got %d %s called=%v", code, resp, e.stub.called)
			}
		})
	}
	e := newRiderEnv(&locationsStub{})
	if code, _ := e.ping(domain.RoleRider, "/api/riders/not-a-uuid/location", `{"lat":1,"lng":1}`); code != http.StatusBadRequest || e.stub.called {
		t.Errorf("bad rider id: got %d", code)
	}
}

func TestLocationForbiddenFromUsecaseIs403(t *testing.T) {
	e := newRiderEnv(&locationsStub{err: domain.NewError(domain.ErrForbidden, "a rider can only update their own location")})
	if code, _ := e.ping(domain.RoleRider, "/api/riders/"+riderUUID+"/location", `{"lat":1,"lng":1}`); code != http.StatusForbidden {
		t.Fatalf("got %d, want 403", code)
	}
}
