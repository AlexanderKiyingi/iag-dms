-- 0017: each attachment records the app it was uploaded from.
--
-- dms_attachments is the file store every IAG frontend uploads to, not only
-- Distribution. Staff outside Distribution may now upload and read files
-- (dms.attachments), and they see only their own app's: the app is the
-- X-IAG-App header on the upload, and lists and downloads match on it.
-- Distribution's full view (dms.view_overview) still sees every file.
--
-- Rows from before this have app '' and stay visible to the full view only.
-- Additive and re-runnable.

ALTER TABLE dms_attachments
    ADD COLUMN IF NOT EXISTS app TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_dms_attachments_app_owner
    ON dms_attachments (app, owner_type, owner_id);
