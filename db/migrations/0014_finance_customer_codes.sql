-- 0014: Finance customer codes on distributors and outlets (decision C1).
--
-- Finance owns IAG's customers: the businesses IAG invoices. A distributor is
-- one of them, so it carries its Finance customer code (one distributor per
-- Finance customer). Outlets stay Distribution's own list: they are the
-- distributor's customers, not IAG's. An outlet IAG delivers to and invoices
-- directly may carry the Finance customer it is billed as; several outlets of
-- one chain may share a code. '' means no link.
--
-- Additive and re-runnable. Never edit this file once applied; add a new one.

ALTER TABLE dms_distributors ADD COLUMN IF NOT EXISTS finance_customer_code TEXT NOT NULL DEFAULT '';
ALTER TABLE dms_outlets      ADD COLUMN IF NOT EXISTS finance_customer_code TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS dms_distributors_finance_customer_uidx
    ON dms_distributors (finance_customer_code)
    WHERE finance_customer_code <> '';
CREATE INDEX IF NOT EXISTS dms_outlets_finance_customer_idx
    ON dms_outlets (finance_customer_code)
    WHERE finance_customer_code <> '';
