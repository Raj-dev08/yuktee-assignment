CREATE TABLE IF NOT EXISTS lead_notifications (
    lead_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    vendor_message_id TEXT,

    PRIMARY KEY (lead_id, idempotency_key)
);