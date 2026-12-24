package redis_test

import (
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/tomato-live/backend/internal/domain"
	redisrepo "github.com/tomato-live/backend/internal/repo/redis"
	"github.com/tomato-live/backend/internal/testredis"
)

const (
	baseLat, baseLng = 12.97, 77.59
	kmPerDegLat      = 111.2 // good to ~0.1%
)

var t0 = time.Unix(1_800_000_000, 0)

type env struct {
	ctx    context.Context
	client *goredis.Client
	prefix string
	repo   *redisrepo.Locations
}

func newEnv(t *testing.T) env {
	t.Helper()
	client, prefix := testredis.New(t)
	return env{context.Background(), client, prefix, redisrepo.NewLocations(client, prefix)}
}

// ping places a rider kmNorth kilometres north of the base point.
func (e env) ping(t *testing.T, id string, kmNorth float64, at time.Time) {
	t.Helper()
	if err := e.repo.SavePing(e.ctx, id, baseLat+kmNorth/kmPerDegLat, baseLng, at); err != nil {
		t.Fatal(err)
	}
}

func (e env) nearest(t *testing.T, radiusKm float64, limit int, now time.Time) []domain.NearbyRider {
	t.Helper()
	got, err := e.repo.NearestOnline(e.ctx, baseLat, baseLng, radiusKm, limit, now)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func ids(riders []domain.NearbyRider) []string {
	out := make([]string, len(riders))
	for i, r := range riders {
		out[i] = r.ID
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestNearestComesBackClosestFirstWithDistances(t *testing.T) {
	e := newEnv(t)
	e.ping(t, "far", 4, t0)
	e.ping(t, "near", 0.5, t0)
	e.ping(t, "mid", 2, t0)

	got := e.nearest(t, 10, 10, t0)
	if !equal(ids(got), []string{"near", "mid", "far"}) {
		t.Fatalf("order: %v", ids(got))
	}
	for i, want := range []float64{0.5, 2, 4} {
		if math.Abs(got[i].DistanceKm-want) > want*0.02 {
			t.Errorf("%s: distance %.3f km, want about %.1f", got[i].ID, got[i].DistanceKm, want)
		}
	}
	if math.Abs(got[0].Lat-(baseLat+0.5/kmPerDegLat)) > 1e-4 || math.Abs(got[0].Lng-baseLng) > 1e-4 {
		t.Errorf("position not returned: %+v", got[0])
	}
}

func TestNearestRespectsRadiusAndLimit(t *testing.T) {
	e := newEnv(t)
	for i, km := range []float64{1, 2, 3, 4, 8} {
		e.ping(t, fmt.Sprintf("r%d", i), km, t0)
	}
	if got := ids(e.nearest(t, 5, 10, t0)); !equal(got, []string{"r0", "r1", "r2", "r3"}) {
		t.Errorf("radius 5 km: %v", got)
	}
	if got := ids(e.nearest(t, 5, 2, t0)); !equal(got, []string{"r0", "r1"}) {
		t.Errorf("limit 2: %v", got)
	}
	if got := e.nearest(t, 0.5, 10, t0); len(got) != 0 {
		t.Errorf("nobody within 0.5 km, got %v", ids(got))
	}
}

func TestRidersSilentForSixtySecondsAreOffline(t *testing.T) {
	e := newEnv(t)
	e.ping(t, "rider", 1, t0)

	for _, tc := range []struct {
		after  time.Duration
		online bool
	}{
		{0, true}, {30 * time.Second, true}, {59 * time.Second, true}, {60 * time.Second, false}, {61 * time.Second, false},
	} {
		// Pings land again each round so one eviction cannot hide the next case.
		e.ping(t, "rider", 1, t0)
		got := e.nearest(t, 5, 10, t0.Add(tc.after))
		if (len(got) == 1) != tc.online {
			t.Errorf("silent %v: online=%v, want %v", tc.after, len(got) == 1, tc.online)
		}
	}
}

func TestOfflineRidersAreRemovedFromRedis(t *testing.T) {
	e := newEnv(t)
	e.ping(t, "gone", 1, t0)
	e.ping(t, "here", 2, t0.Add(50*time.Second))

	got := e.nearest(t, 5, 10, t0.Add(70*time.Second))
	if !equal(ids(got), []string{"here"}) {
		t.Fatalf("got %v", ids(got))
	}
	if n := e.client.ZCard(e.ctx, e.prefix+"riders:seen").Val(); n != 1 {
		t.Errorf("last-seen set has %d entries, want 1", n)
	}
	if n := e.client.ZCard(e.ctx, e.prefix+"riders:geo").Val(); n != 1 {
		t.Errorf("geo set has %d entries, want 1", n)
	}
}

func TestOfflineRidersDoNotCrowdOutOnlineOnes(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 10; i++ {
		e.ping(t, fmt.Sprintf("stale-%d", i), 0.1*float64(i+1), t0) // all closer than the online riders
	}
	e.ping(t, "online-a", 3, t0.Add(90*time.Second))
	e.ping(t, "online-b", 4, t0.Add(90*time.Second))

	got := e.nearest(t, 10, 2, t0.Add(100*time.Second))
	if !equal(ids(got), []string{"online-a", "online-b"}) {
		t.Fatalf("limit 2 should give the two online riders, got %v", ids(got))
	}
}

func TestAPingMovesTheRiderAndRevivesThem(t *testing.T) {
	e := newEnv(t)
	e.ping(t, "a", 1, t0)
	e.ping(t, "b", 2, t0)
	e.ping(t, "a", 5, t0.Add(10*time.Second)) // a moves away: same rider, no duplicate

	got := e.nearest(t, 10, 10, t0.Add(10*time.Second))
	if !equal(ids(got), []string{"b", "a"}) {
		t.Fatalf("after moving: %v", ids(got))
	}
	if n := e.client.ZCard(e.ctx, e.prefix+"riders:geo").Val(); n != 2 {
		t.Fatalf("a rider must exist once, got %d entries", n)
	}

	// b goes silent, then pings again and is back.
	if got := e.nearest(t, 10, 10, t0.Add(75*time.Second)); len(got) != 0 {
		t.Fatalf("both silent for over 60s, got %v", ids(got))
	}
	e.ping(t, "b", 2, t0.Add(80*time.Second))
	if got := e.nearest(t, 10, 10, t0.Add(81*time.Second)); !equal(ids(got), []string{"b"}) {
		t.Fatalf("b should be back, got %v", ids(got))
	}
}

func TestManyRidersPingingAtOnce(t *testing.T) {
	e := newEnv(t)
	const riders, pings = 100, 20
	var wg sync.WaitGroup
	for r := 0; r < riders; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := 0; p < pings; p++ {
				if err := e.repo.SavePing(e.ctx, fmt.Sprintf("rider-%03d", r), baseLat+float64(r)*0.0001, baseLng, t0.Add(time.Duration(p)*time.Second)); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()

	got := e.nearest(t, 50, 1000, t0.Add(30*time.Second))
	if len(got) != riders {
		t.Fatalf("got %d riders, want %d", len(got), riders)
	}
	if n := e.client.ZCard(e.ctx, e.prefix+"riders:seen").Val(); n != riders {
		t.Fatalf("last-seen has %d entries, want %d", n, riders)
	}
}

func TestNobodyOnlineGivesAnEmptyResult(t *testing.T) {
	e := newEnv(t)
	if got := e.nearest(t, 10, 10, t0); len(got) != 0 {
		t.Fatalf("got %v", ids(got))
	}
}
