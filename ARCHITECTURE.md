# Architecture

One Go program (API + background worker) backed by Postgres and Redis. Postgres is the source of truth and the referee for every race; Redis holds what changes every few seconds (rider positions, the job queue, live events).

See [docs/end-to-end-flow.md](docs/end-to-end-flow.md) for the detailed API, Redis, Postgres, and worker sequence from checkout to delivery.

```mermaid
flowchart TD
  C[Customer] -->|POST /api/orders| API
  RS[Restaurant] -->|status| API
  PAY[Payment provider] -->|signed webhook| API
  RD[Rider app] -->|ping every 5s, offers, accept| API
  C -.->|GET /track SSE| API

  subgraph App["One Go program"]
    API["handlers → usecase → repo"]
    W["worker (Asynq)"]
  end

  API --> PG[("PostgreSQL<br/>orders, offers, riders.load")]
  API --> RE[("Redis<br/>GEO, queue, pub/sub")]
  W --> PG
  W --> RE
  RE -- "dispatch jobs" --> W
  RE -- "live order events" --> API
```

## Layers

`handlers/` (HTTP, SSE) and `worker/` (queue jobs) decode, validate and call **one** usecase. `usecase/` holds the rules and transactions and declares the repo interfaces it needs. `repo/` is exactly one of Postgres, Redis or an external API. `domain/` is plain types and pure rules (status table, ETA, delay rules). Calls only go one way; usecases are tested with fakes, and the races are tested on real Postgres and Redis.

## Order life

```
PLACED ─pay→ ACCEPTED ─→ READY ─→ PICKED_UP ─→ DELIVERED          (any non-final state can be CANCELLED by the roles allowed to)
```

1. **Create** with an `Idempotency-Key`: the key row and the order are written in one transaction, so a retry returns the original and a different body is a 409.
2. **Pay:** the webhook's HMAC is checked over the raw bytes, then timestamp (±300s), event id (replay), and amount. Acceptance needs `paid`.
3. **READY** commits, then a `dispatch:offer` job is queued.
4. **Dispatch** (below) gives the order one rider.
5. **Rider** picks up and delivers; delivery or cancellation frees the rider's slot.
6. **Tracking:** every change and every rider ping is published to Redis `order:<id>`; the customer's SSE stream turns that into `status` / `location` events with an ETA.

## Dispatch and the guarantees

| Guarantee | How |
|---|---|
| An order never has two riders | The order row is locked for every offer, accept, expiry and cancel; a partial unique index allows one PENDING and one ACCEPTED offer per order; assignment only succeeds while the order is READY and unassigned |
| A rider never exceeds capacity | A slot is reserved with `UPDATE riders SET load = load+1 WHERE load < capacity` when the offer is made (a pending offer counts); `CHECK (load BETWEEN 0 AND capacity)` backs it up |
| A late accept never wins | Accept checks `expires_at` inside its own transaction, so it fails with 409 even before the expiry job has run |
| Nothing is lost on a crash | Jobs re-read state under lock and are safe to run twice; a sweep every 10s re-queues READY orders with no offer and offers past their time |
| No deadlocks | Locks are always taken in the order: order, offer, rider |

Offer flow: pick the nearest online riders within 5 km (Redis GEO), try them nearest first, skip anyone full or recently timed out for this order, reserve a slot, create a 30s offer, queue a delayed expiry job. No accept in 30s: the offer expires, the slot is released, the next rider is offered.

## Data model

| Table | Holds |
|---|---|
| `users`, `customers`, `restaurants` (lat, lng), `riders` (capacity, load) | actors and roles |
| `orders` | status, `total_cents`, items (JSONB), drop location, `paid`, `rider_id` |
| `idempotency_keys` | (customer, key) → request hash, order |
| `order_events` | every status change with actor and time |
| `payment_events` | one row per accepted payment event id (replay guard) |
| `offers` | order, rider, status (PENDING / ACCEPTED / EXPIRED / CANCELLED), `expires_at` |
| `schema_migrations` | applied migration files |

`riders.load` = undelivered assigned orders + pending offers. Only the rider repo changes it.

Redis: `riders:geo` (GEO) and `riders:seen` (last ping, unix ms) for locations; `rider:orders:<id>` (orders a rider carries, so a ping needs no Postgres read); `order:<id>` pub/sub channels; Asynq's own queue keys.

## Trade-offs

| Choice | Gain | Cost |
|---|---|---|
| Postgres row locks for dispatch, not Redis locks | One system decides; correct after crashes and restarts | Each offer or accept is a short transaction on one order row |
| Offer to one rider at a time (30s) | No stampede, simple, no wasted offers | Worst-case assignment is slower when riders ignore offers; a broadcast would be faster but needs races resolved |
| Slot reserved at offer time | Capacity can never be exceeded, even with offers in flight | A rider with pending offers looks full for 30s |
| Rider who timed out is skipped for this order for 5 min | A small pool cannot loop on the same riders | After 5 min they can be offered it again |
| Locations only in Redis | Pings never touch Postgres (20 writes/s at 100 riders, thousands/s possible) | No location history; a Redis restart empties it until riders ping again (within 5s) |
| Offline = no ping for 60s, evicted lazily by the nearest query | No timer per rider | Stale entries sit in Redis until the next query |
| Asynq worker in the same program | One deployable; jobs retry and can be delayed | Not independently scalable (run more instances: jobs are idempotent) |
| 10s sweep as well as event-driven jobs | Heals lost jobs and empty-pool moments | Up to 10s delay in those cases |
| Redis pub/sub + SSE, one subscription per open stream | Simple, instant | At-most-once delivery (a reconnect gets a fresh snapshot); fine for hundreds of live orders, then switch to one shared pattern subscription |
| Rider's orders kept in a Redis set | Ping stays Postgres-free | If the set write fails, that order gets no location events (status events still arrive) |
| Straight-line ETA × 1.3 at 25 km/h | No routing service, cheap | Rough; the 1.3 factor stands in for roads |
| Money as integer cents, API shows decimals | No rounding errors | Conversion at the edge |
| Hand-written OpenAPI plus a test that fails on an undocumented route | Exact control over the contract | Written by hand; the test prevents drift |
| One city, no partitioning | Simple | Past about 5,000 online riders, split GEO keys by area |

## Planned

AI support (`POST /api/support/ask`: tool calls over real order data, delay reason decided in code), a load simulator, and the live deployment. See the feature status in `README.md`.
