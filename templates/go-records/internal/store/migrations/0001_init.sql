-- Schema version 1: records and their idempotency receipts (plan KTD10).
-- A receipt is written in the same transaction as its record; the receipt's
-- primary key is the only lock a write takes.
CREATE TABLE records (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    payload        jsonb       NOT NULL,
    schema_version integer     NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE receipts (
    idempotency_key text        PRIMARY KEY,
    request_hash    text        NOT NULL,
    record_id       bigint      NOT NULL REFERENCES records (id),
    response        bytea       NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now()
);
