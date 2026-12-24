-- name: RestaurantLocation :one
SELECT lat, lng FROM restaurants WHERE user_id = $1;

-- name: ReserveRiderSlot :execrows
UPDATE riders SET load = load + 1 WHERE user_id = $1 AND load < capacity;

-- name: ReleaseRiderSlot :exec
UPDATE riders SET load = load - 1 WHERE user_id = $1;

-- name: CreateOffer :exec
INSERT INTO offers (id, order_id, rider_id, status, expires_at, created_at)
VALUES ($1, $2, $3, 'PENDING', $4, $5);

-- name: GetOffer :one
SELECT * FROM offers WHERE id = $1;

-- name: LockOffer :one
SELECT * FROM offers WHERE id = $1 FOR UPDATE;

-- name: SetOfferStatus :exec
UPDATE offers SET status = $2, responded_at = now() WHERE id = $1;

-- name: HasPendingOffer :one
SELECT EXISTS (SELECT 1 FROM offers WHERE order_id = $1 AND status = 'PENDING');

-- name: RecentlyOfferedRiderIDs :many
SELECT DISTINCT rider_id FROM offers WHERE order_id = $1 AND created_at > $2;

-- name: CancelPendingOffer :many
UPDATE offers SET status = 'CANCELLED', responded_at = now()
WHERE order_id = $1 AND status = 'PENDING'
RETURNING rider_id;

-- name: AssignRider :execrows
UPDATE orders SET rider_id = $2, updated_at = now()
WHERE id = $1 AND status = 'READY' AND rider_id IS NULL;

-- name: PendingOffersForRider :many
SELECT id, order_id, expires_at FROM offers
WHERE rider_id = $1 AND status = 'PENDING' AND expires_at > $2
ORDER BY created_at;

-- name: OverduePendingOfferIDs :many
SELECT id FROM offers WHERE status = 'PENDING' AND expires_at <= $1 ORDER BY expires_at LIMIT $2;

-- name: WaitingOrderIDs :many
SELECT o.id FROM orders o
WHERE o.status = 'READY' AND o.rider_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM offers f WHERE f.order_id = o.id AND f.status = 'PENDING')
ORDER BY o.updated_at
LIMIT $1;
