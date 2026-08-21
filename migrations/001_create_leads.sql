CREATE TABLE IF NOT EXISTS leads (
    id TEXT PRIMARY KEY,

    status TEXT NOT NULL DEFAULT 'available',

    acted_by TEXT,
    details TEXT,

    attempts INT NOT NULL DEFAULT 0,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_expires_at TIMESTAMPTZ,

    CONSTRAINT leads_status_check
        CHECK (status IN ('available', 'processing', 'completed', 'failed'))
);