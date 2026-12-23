-- name: InsertPaymentEvent :execrows
INSERT INTO payment_events (id, order_id, amount_cents)
VALUES ($1, $2, $3)
ON CONFLICT (id) DO NOTHING;

-- name: SetOrderPaid :exec
UPDATE orders SET paid = true, updated_at = now() WHERE id = $1;
