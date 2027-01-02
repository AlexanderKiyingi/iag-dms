-- 0019: folders for the shared file store, one tree per app.
--
-- Files stay in dms_attachments; a file may name one folder. Folders refer to
-- their parent and files refer to their folder by id, so renaming or moving a
-- folder moves no file. A folder that holds files or folders cannot be removed.
-- The app is the X-IAG-App of the caller, as for attachments. Additive and
-- re-runnable.

CREATE TABLE IF NOT EXISTS dms_folders (
    id          TEXT PRIMARY KEY,
    app         TEXT NOT NULL,
    name        TEXT NOT NULL,
    parent_id   TEXT REFERENCES dms_folders (id) ON DELETE RESTRICT,
    description TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One name per app and parent, top level included, ignoring case.
CREATE UNIQUE INDEX IF NOT EXISTS idx_dms_folders_unique_name
    ON dms_folders (app, COALESCE(parent_id, ''), lower(name));

ALTER TABLE dms_attachments
    ADD COLUMN IF NOT EXISTS folder_id TEXT REFERENCES dms_folders (id) ON DELETE RESTRICT;

CREATE INDEX IF NOT EXISTS idx_dms_attachments_folder ON dms_attachments (folder_id);
