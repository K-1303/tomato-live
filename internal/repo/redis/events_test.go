package redis_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	redisrepo "github.com/tomato-live/backend/internal/repo/redis"
)

func (e env) events() *redisrepo.Events { return redisrepo.NewEvents(e.client, e.prefix) }

func next(t *testing.T, ch <-chan domain.TrackEvent) domain.TrackEvent {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("subscription closed")
		}
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
	}
	return domain.TrackEvent{}
}

func TestSubscriberReceivesWhatIsPublishedAfterSubscribeReturns(t *testing.T) {
	e := newEnv(t)
	ev := e.events()
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	ch, err := ev.Subscribe(ctx, "o1")
	if err != nil {
		t.Fatal(err)
	}
	// Publishing straight after Subscribe returns must not be missed.
	want := domain.TrackEvent{Type: domain.TrackLocation, Lat: 12.5, Lng: 77.25}
	if err := ev.Publish(e.ctx, "o1", want); err != nil {
		t.Fatal(err)
	}
	if got := next(t, ch); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	status := domain.TrackEvent{Type: domain.TrackStatus, Status: domain.OrderPickedUp, RiderID: "r1"}
	ev.Publish(e.ctx, "o1", status)
	if got := next(t, ch); got != status {
		t.Fatalf("got %+v, want %+v", got, status)
	}
}

func TestSubscribersOnlySeeTheirOwnOrder(t *testing.T) {
	e := newEnv(t)
	ev := e.events()
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	one, _ := ev.Subscribe(ctx, "o1")
	two, _ := ev.Subscribe(ctx, "o2")

	ev.Publish(e.ctx, "o2", domain.TrackEvent{Type: domain.TrackStatus, Status: domain.OrderReady})
	if got := next(t, two); got.Status != domain.OrderReady {
		t.Fatalf("o2 got %+v", got)
	}
	select {
	case got := <-one:
		t.Fatalf("o1 got another order's event: %+v", got)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestEveryWatcherOfAnOrderGetsTheEvent(t *testing.T) {
	e := newEnv(t)
	ev := e.events()
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	const watchers = 20
	chans := make([]<-chan domain.TrackEvent, watchers)
	for i := range chans {
		var err error
		if chans[i], err = ev.Subscribe(ctx, "o1"); err != nil {
			t.Fatal(err)
		}
	}
	ev.Publish(e.ctx, "o1", domain.TrackEvent{Type: domain.TrackLocation, Lat: 1, Lng: 2})
	var wg sync.WaitGroup
	for _, ch := range chans {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := next(t, ch); got.Lat != 1 {
				t.Errorf("got %+v", got)
			}
		}()
	}
	wg.Wait()
}

func TestSubscriptionClosesWhenTheContextEnds(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(e.ctx)
	ch, err := e.events().Subscribe(ctx, "o1")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("unexpected event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("channel still open")
	}
}

func TestPublishWithNobodyListeningIsFine(t *testing.T) {
	e := newEnv(t)
	if err := e.events().Publish(e.ctx, "nobody", domain.TrackEvent{Type: domain.TrackStatus}); err != nil {
		t.Fatal(err)
	}
}

func TestRiderOrdersTrackAndUntrack(t *testing.T) {
	e := newEnv(t)
	ev := e.events()
	for _, o := range []string{"a", "b", "a"} {
		if err := ev.TrackRider(e.ctx, "r1", o); err != nil {
			t.Fatal(err)
		}
	}
	ev.TrackRider(e.ctx, "r2", "c")
	got, _ := ev.RiderOrders(e.ctx, "r1")
	if len(got) != 2 {
		t.Fatalf("r1 carries %v, want a and b once each", got)
	}
	ev.UntrackRider(e.ctx, "r1", "a")
	if got, _ = ev.RiderOrders(e.ctx, "r1"); len(got) != 1 || got[0] != "b" {
		t.Fatalf("after untrack: %v", got)
	}
	if got, _ = ev.RiderOrders(e.ctx, "nobody"); len(got) != 0 {
		t.Fatalf("unknown rider: %v", got)
	}
}

func TestPositionReturnsTheLatestPing(t *testing.T) {
	e := newEnv(t)
	if _, ok, err := e.repo.Position(e.ctx, "r1"); err != nil || ok {
		t.Fatalf("never pinged: ok=%v err=%v", ok, err)
	}
	e.ping(t, "r1", 0, t0)
	e.ping(t, "r1", 1, t0)
	p, ok, err := e.repo.Position(e.ctx, "r1")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if want := baseLat + 1/kmPerDegLat; p.Lat < want-0.0001 || p.Lat > want+0.0001 || p.Lng < baseLng-0.0001 || p.Lng > baseLng+0.0001 {
		t.Fatalf("got %+v, want about (%v, %v)", p, want, baseLng)
	}
}
