package handlers

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

type trackStub struct {
	err       error
	snapshot  domain.TrackUpdate
	updates   chan domain.TrackUpdate
	gotCaller domain.Principal
	gotID     string
}

func (s *trackStub) Subscribe(_ context.Context, caller domain.Principal, id string) (domain.TrackUpdate, <-chan domain.TrackUpdate, error) {
	s.gotCaller, s.gotID = caller, id
	return s.snapshot, s.updates, s.err
}

func newTrackStub() *trackStub {
	return &trackStub{
		snapshot: domain.TrackUpdate{Type: "snapshot", Status: domain.OrderAccepted},
		updates:  make(chan domain.TrackUpdate, 4),
	}
}

func trackServer(stub *trackStub) (*httptest.Server, *usecase.Auth) {
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	return httptest.NewServer(NewRouter(Deps{Auth: auth, Tracking: stub})), auth
}

func openTrack(t *testing.T, srv *httptest.Server, auth *usecase.Auth, role domain.Role, id string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/orders/"+id+"/track", nil)
	if role != "" {
		token, _ := auth.SignToken("user-1", role)
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// frame reads one SSE frame (event name and data) from the stream.
func frame(t *testing.T, r *bufio.Reader) (event, data string) {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && event != "":
			return event, data
		}
	}
}

const trackOrderID = "77777777-7777-4777-8777-777777777777"

func TestTrackIsForCustomersAndAdminsWithALogin(t *testing.T) {
	stub := newTrackStub()
	srv, auth := trackServer(stub)
	defer srv.Close()
	for role, want := range map[domain.Role]int{
		"": http.StatusUnauthorized, domain.RoleRestaurant: http.StatusForbidden, domain.RoleRider: http.StatusForbidden,
	} {
		if got := openTrack(t, srv, auth, role, trackOrderID).StatusCode; got != want {
			t.Errorf("role %q: got %d, want %d", role, got, want)
		}
	}
	if stub.gotID != "" {
		t.Fatal("usecase must not run for rejected callers")
	}
}

func TestTrackRejectsBadIDAndMapsUsecaseErrors(t *testing.T) {
	stub := newTrackStub()
	srv, auth := trackServer(stub)
	defer srv.Close()
	if got := openTrack(t, srv, auth, domain.RoleCustomer, "xyz").StatusCode; got != http.StatusBadRequest {
		t.Errorf("bad id: got %d", got)
	}
	stub.err = domain.NewError(domain.ErrNotFound, "order not found")
	resp := openTrack(t, srv, auth, domain.RoleCustomer, trackOrderID)
	if resp.StatusCode != http.StatusNotFound || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Errorf("not found: got %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestTrackStreamsSnapshotThenUpdatesThenEnd(t *testing.T) {
	stub := newTrackStub()
	srv, auth := trackServer(stub)
	defer srv.Close()

	resp := openTrack(t, srv, auth, domain.RoleCustomer, strings.ToUpper(trackOrderID))
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("got %d %v", resp.StatusCode, resp.Header)
	}
	if stub.gotID != trackOrderID || stub.gotCaller.Role != domain.RoleCustomer {
		t.Fatalf("usecase got %q %+v", stub.gotID, stub.gotCaller)
	}
	r := bufio.NewReader(resp.Body)

	if ev, data := frame(t, r); ev != "snapshot" || data != `{"status":"ACCEPTED","rider_id":null,"location":null,"eta_seconds":null}` {
		t.Fatalf("snapshot: %s %s", ev, data)
	}
	eta := 312
	stub.updates <- domain.TrackUpdate{Type: "location", Status: domain.OrderPickedUp, RiderID: "rider-1", Rider: &domain.Point{Lat: 12.5, Lng: 77.25}, ETASeconds: &eta}
	if ev, data := frame(t, r); ev != "location" || data != `{"status":"PICKED_UP","rider_id":"rider-1","location":{"lat":12.5,"lng":77.25},"eta_seconds":312}` {
		t.Fatalf("update: %s %s", ev, data)
	}
	stub.updates <- domain.TrackUpdate{Type: "status", Status: domain.OrderDelivered, RiderID: "rider-1"}
	if ev, _ := frame(t, r); ev != "status" {
		t.Fatalf("got %s", ev)
	}
	close(stub.updates)
	if ev, _ := frame(t, r); ev != "end" {
		t.Fatalf("got %s, want end", ev)
	}
}

func TestTrackSendsHeartbeatsWhileIdle(t *testing.T) {
	stub := newTrackStub()
	router := chi.NewRouter()
	router.Get("/orders/{id}/track", trackHandler{stub, 20 * time.Millisecond}.track)
	srv := httptest.NewServer(router)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/orders/" + trackOrderID + "/track")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	frame(t, r) // snapshot
	got := make(chan string, 1)
	go func() {
		line, _ := r.ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if line != ": keep-alive\n" {
			t.Fatalf("got %q", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no heartbeat")
	}
}
