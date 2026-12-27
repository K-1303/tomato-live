# Order flow: API, Postgres, Redis, and worker

Read top to bottom. **Postgres saves the order and assignment. Redis helps find
riders, run background jobs, and stream live updates.**

```mermaid
sequenceDiagram
    autonumber
    participant C as Customer
    participant P as Payment provider
    participant S as Restaurant app
    participant D as Rider app
    participant A as Go API
    participant DB as Postgres
    participant R as Redis
    participant Q as Asynq queue
    participant W as Worker

    loop Rider pings every 5 seconds
        D->>A: POST rider location
        A->>R: Save location and last-seen time
    end

    C->>A: POST create order
    A->>DB: Save PLACED order and idempotency key
    DB-->>A: Order created
    A-->>C: 201 with order ID

    C->>A: GET order tracking stream
    A->>DB: Check order access
    A->>R: Subscribe to order channel
    A->>DB: Reload order snapshot
    A-->>C: SSE snapshot with current status

    P->>A: POST signed payment webhook
    A->>A: Verify signature and timestamp
    A->>DB: Lock order, check amount, save event, mark paid
    DB-->>A: Payment saved

    S->>A: POST status ACCEPTED
    A->>DB: Save status
    A->>R: Publish status update
    R-->>A: Order-channel event
    A-->>C: SSE status update
    S->>A: POST status READY
    A->>DB: Save status
    A->>Q: Queue dispatch job
    A->>R: Publish status update
    R-->>A: Order-channel event
    A-->>C: SSE status update

    Q->>W: Dispatch job
    W->>R: Find nearest online riders with GEO
    W->>DB: Save one pending offer and reserve rider capacity
    W->>Q: Schedule expiry in 30 seconds

    loop Rider app checks for offers
        D->>A: GET rider offers
        A->>DB: Read rider's open offers
        A-->>D: Offer list
    end

    alt Rider accepts in time
        D->>A: POST accept offer
        A->>DB: Set rider_id and mark offer accepted
        A->>R: Add order to rider set and publish assignment
        R-->>A: Order-channel event
        A-->>C: SSE assignment update
    else Rider does not accept
        Q->>W: Delayed expiry job
        W->>DB: Expire offer and free rider capacity
        W->>Q: Queue another dispatch attempt
    end

    D->>A: POST status PICKED_UP
    A->>DB: Save PICKED_UP
    A->>R: Publish pickup status
    R-->>A: Order-channel event
    A-->>C: SSE PICKED_UP update

    loop While delivering the order
        D->>A: POST rider location
        A->>R: Update GEO location
        A->>R: Publish location for rider's active orders
        R-->>A: Order-channel event
        A-->>C: SSE location and ETA update
    end

    D->>A: POST status DELIVERED
    A->>DB: Save DELIVERED and free capacity
    A->>R: Publish status and stop rider tracking
    R-->>A: Order-channel event
    A-->>C: SSE status update. Stream ends at delivery.
```

## API calls

`:id` and `:offerId` stand for UUIDs in these route paths.

- Customer: `POST /api/orders` (send `Idempotency-Key`)
- Payment provider: `POST /api/payments/webhook` (send `X-Signature`)
- Restaurant and rider: `POST /api/orders/:id/status`
- Rider app: `POST /api/riders/:id/location`
- Rider app: `GET /api/riders/:id/offers`
- Rider app: `POST /api/riders/:id/offers/:offerId/accept`
- Customer: `GET /api/orders/:id/track` (SSE)

Protected calls use a Bearer token. The payment webhook uses its signature instead.

## The important parts

- **Dispatch starts at `READY`.** The API queues a job in Redis; the worker uses
  Redis GEO to find a nearby rider, then saves the offer in Postgres.
- **Only one rider gets an offer at a time.** The rider app polls its offers
  endpoint. `rider_id` is set only when the rider accepts.
- **If nobody is eligible**, the periodic sweep retries waiting orders every
  10 seconds. If an offer is ignored, its 30-second expiry frees capacity and
  queues another attempt. Late accepts are rejected using the expiry timestamp.
- **Live updates use Redis Pub/Sub.** The API forwards status and location
  events to the customer's SSE connection. A reconnect gets a fresh snapshot
  from Postgres.

For the implementation, see [route registration](../internal/handlers/server.go),
[dispatch logic](../internal/usecase/dispatch.go),
[Redis queue](../internal/repo/redis/queue.go),
[Redis locations](../internal/repo/redis/locations.go), and
[Redis events](../internal/repo/redis/events.go).
