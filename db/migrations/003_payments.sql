CREATE TABLE payment_events (
    id TEXT PRIMARY KEY,
    order_id UUID NOT NULL REFERENCES orders(id),
    amount_cents BIGINT NOT NULL CHECK (amount_cents > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX payment_events_order_idx ON payment_events (order_id);
