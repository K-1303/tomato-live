CREATE TABLE offers (
    id UUID PRIMARY KEY,
    order_id UUID NOT NULL REFERENCES orders(id),
    rider_id UUID NOT NULL REFERENCES riders(user_id),
    status TEXT NOT NULL CHECK (status IN ('PENDING', 'ACCEPTED', 'EXPIRED', 'CANCELLED')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    responded_at TIMESTAMPTZ
);

-- An order has at most one open offer and at most one accepted offer, whatever the code does.
CREATE UNIQUE INDEX offers_one_pending_per_order ON offers (order_id) WHERE status = 'PENDING';
CREATE UNIQUE INDEX offers_one_accepted_per_order ON offers (order_id) WHERE status = 'ACCEPTED';

CREATE INDEX offers_order_idx ON offers (order_id);
CREATE INDEX offers_rider_pending_idx ON offers (rider_id) WHERE status = 'PENDING';
CREATE INDEX offers_expiry_idx ON offers (expires_at) WHERE status = 'PENDING';

-- READY orders still waiting for a rider, oldest first (updated_at is when they became READY).
CREATE INDEX orders_waiting_idx ON orders (updated_at) WHERE status = 'READY' AND rider_id IS NULL;
