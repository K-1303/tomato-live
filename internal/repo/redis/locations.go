// Package redis is the Redis repo: rider locations, the job queue and live order events.
package redis

import (
	"context"
	"fmt"
	"time"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"

	goredis "github.com/redis/go-redis/v9"
)

var _ usecase.LocationRepo = (*Locations)(nil)

// evictStale removes riders last seen at or before ARGV[1] from both keys, atomically,
// so a ping arriving meanwhile cannot be lost.
var evictStale = goredis.NewScript(`
local stale = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1])
for _, rider in ipairs(stale) do
  redis.call('ZREM', KEYS[1], rider)
  redis.call('ZREM', KEYS[2], rider)
end
return #stale
`)

// Locations keeps positions in a GEO set and last-seen times (unix ms) in a sorted set.
type Locations struct {
	client  *goredis.Client
	geoKey  string
	seenKey string
}

// NewLocations uses keys <prefix>riders:geo and <prefix>riders:seen; tests pass a unique prefix.
func NewLocations(client *goredis.Client, prefix string) *Locations {
	return &Locations{client: client, geoKey: prefix + "riders:geo", seenKey: prefix + "riders:seen"}
}

// SavePing records the rider's position and last-seen time in one atomic write.
func (l *Locations) SavePing(ctx context.Context, riderID string, lat, lng float64, at time.Time) error {
	pipe := l.client.TxPipeline()
	pipe.GeoAdd(ctx, l.geoKey, &goredis.GeoLocation{Name: riderID, Longitude: lng, Latitude: lat})
	pipe.ZAdd(ctx, l.seenKey, goredis.Z{Score: float64(at.UnixMilli()), Member: riderID})
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("save ping: %w", err)
	}
	return nil
}

// NearestOnline returns up to limit riders within radiusKm, nearest first, that pinged
// less than domain.RiderOnlineWindow before now. Offline riders are evicted first so they
// cannot crowd out online ones when the limit is applied.
func (l *Locations) NearestOnline(ctx context.Context, lat, lng, radiusKm float64, limit int, now time.Time) ([]domain.NearbyRider, error) {
	cutoff := now.Add(-domain.RiderOnlineWindow).UnixMilli()
	if err := evictStale.Run(ctx, l.client, []string{l.seenKey, l.geoKey}, cutoff).Err(); err != nil {
		return nil, fmt.Errorf("evict offline riders: %w", err)
	}
	found, err := l.client.GeoSearchLocation(ctx, l.geoKey, &goredis.GeoSearchLocationQuery{
		GeoSearchQuery: goredis.GeoSearchQuery{
			Longitude: lng, Latitude: lat, Radius: radiusKm, RadiusUnit: "km", Sort: "ASC", Count: limit,
		},
		WithCoord: true, WithDist: true,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("search riders: %w", err)
	}
	riders := make([]domain.NearbyRider, len(found))
	for i, f := range found {
		riders[i] = domain.NearbyRider{ID: f.Name, DistanceKm: f.Dist, Lat: f.Latitude, Lng: f.Longitude}
	}
	return riders, nil
}

// Position returns the rider's latest position; ok is false if they have none (never pinged or evicted).
func (l *Locations) Position(ctx context.Context, riderID string) (p domain.Point, ok bool, err error) {
	pos, err := l.client.GeoPos(ctx, l.geoKey, riderID).Result()
	if err != nil {
		return domain.Point{}, false, fmt.Errorf("rider position: %w", err)
	}
	if len(pos) == 0 || pos[0] == nil {
		return domain.Point{}, false, nil
	}
	return domain.Point{Lat: pos[0].Latitude, Lng: pos[0].Longitude}, true, nil
}
