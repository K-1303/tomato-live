package redis_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/handlers"
	redisrepo "github.com/tomato-live/backend/internal/repo/redis"
	"github.com/tomato-live/backend/internal/usecase"
)

// A ping sent over HTTP must be findable by the nearest-rider query.
func TestPingOverHTTPIsFoundByNearestQuery(t *testing.T) {
	e := newEnv(t)
	auth := usecase.NewAuth([]byte(strings.Repeat("x", 32)))
	router := handlers.NewRouter(handlers.Deps{Auth: auth, Locations: usecase.NewLocations(e.repo, redisrepo.NewEvents(e.client, e.prefix))})

	const near, far = "55555555-5555-4555-8555-555555555555", "66666666-6666-4666-8666-666666666666"
	send := func(id, token string, lat float64) int {
		body := `{"lat":` + ftoa(lat) + `,"lng":77.59}`
		req := httptest.NewRequest(http.MethodPost, "/api/riders/"+id+"/location", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code
	}
	nearToken, _ := auth.SignToken(near, domain.RoleRider)
	farToken, _ := auth.SignToken(far, domain.RoleRider)

	if code := send(near, nearToken, 12.971); code != http.StatusOK {
		t.Fatalf("near ping: %d", code)
	}
	if code := send(far, farToken, 12.99); code != http.StatusOK {
		t.Fatalf("far ping: %d", code)
	}
	if code := send(near, farToken, 12.971); code != http.StatusForbidden {
		t.Fatalf("pinging as someone else: got %d, want 403", code)
	}

	got, err := e.repo.NearestOnline(e.ctx, 12.97, 77.59, 10, 5, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !equal(ids(got), []string{near, far}) {
		t.Fatalf("got %v, want [%s %s]", ids(got), near, far)
	}
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
