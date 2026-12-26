-- 0018: tax on invoices, and which sales go to Finance.
--
-- Nothing is decided in code. dms_sales_settings holds what the Distribution
-- admins chose (one row); a distributor may say for itself whose sales it
-- makes. dms_finance_sales records what Finance was told about each invoice.
-- Everything starts switched off, so applying this changes no behaviour.
--
-- Additive and re-runnable. Never edit this file once applied; add a new one.

CREATE TABLE IF NOT EXISTS dms_sales_settings (
    id         INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    doc        JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 'own' = IAG sells through it, 'independent' = it buys from IAG and sells on
-- for itself, '' = follow the default in the settings.
ALTER TABLE dms_distributors ADD COLUMN IF NOT EXISTS sales_owner TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS dms_finance_sales (
    invoice_id    TEXT PRIMARY KEY,
    status        TEXT NOT NULL,              -- sent | waiting | not_sent
    reason        TEXT NOT NULL DEFAULT '',
    customer_code TEXT NOT NULL DEFAULT '',
    digest        TEXT NOT NULL DEFAULT '',   -- of the last state sent
    revision      BIGINT NOT NULL DEFAULT 0,
    sent_at       TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS dms_finance_sales_status_idx ON dms_finance_sales (status);
