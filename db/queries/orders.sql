-- name: ReserveIdempotencyKey :execrows
INSERT INTO idempotency_keys (customer_id, key, request_hash, order_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (customer_id, key) DO NOTHING;

-- name: GetIdempotencyKey :one
SELECT request_hash, order_id FROM idempotency_keys WHERE customer_id = $1 AND key = $2;

-- name: RestaurantExists :one
SELECT EXISTS (SELECT 1 FROM restaurants WHERE user_id = $1);

-- name: CreateOrder :exec
INSERT INTO orders (id, customer_id, restaurant_id, status, total_cents, items, drop_lat, drop_lng)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: GetOrder :one
SELECT * FROM orders WHERE id = $1;

-- name: LockOrder :one
SELECT * FROM orders WHERE id = $1 FOR UPDATE;

-- name: SetOrderStatus :exec
UPDATE orders SET status = $2, updated_at = now() WHERE id = $1;

-- name: AddOrderEvent :exec
INSERT INTO order_events (order_id, from_status, to_status, actor_id) VALUES ($1, $2, $3, $4);
