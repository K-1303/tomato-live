-- name: OrderTimeline :one
SELECT
    o.status,
    o.paid,
    o.created_at,
    pe.created_at AS paid_at,
    COALESCE(le.created_at, o.created_at) AS status_since,
    ao.responded_at AS assigned_at
FROM orders o
LEFT JOIN LATERAL (
    SELECT oe.created_at
    FROM order_events oe
    WHERE oe.order_id = o.id AND oe.to_status = o.status
    ORDER BY oe.created_at DESC, oe.id DESC
    LIMIT 1
) le ON true
LEFT JOIN LATERAL (
    SELECT payment_events.created_at
    FROM payment_events
    WHERE payment_events.order_id = o.id
    ORDER BY payment_events.created_at DESC
    LIMIT 1
) pe ON true
LEFT JOIN LATERAL (
    SELECT offers.responded_at
    FROM offers
    WHERE offers.order_id = o.id AND offers.status = 'ACCEPTED'
    ORDER BY offers.responded_at DESC
    LIMIT 1
) ao ON true
WHERE o.id = $1;
