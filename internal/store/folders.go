package store

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/iag/dms/backend/internal/models"
)

// Folders need the database: the in-memory mode used for demos keeps none.
var errFoldersNeedDB = errors.New("folders need the database")

const folderCols = `f.id, f.name, COALESCE(f.parent_id,''), COALESCE(p.name,''), f.description, f.created_by, f.created_at,
	(SELECT count(*) FROM dms_attachments x WHERE x.folder_id = f.id),
	(SELECT count(*) FROM dms_folders c WHERE c.parent_id = f.id)`

const folderFrom = ` FROM dms_folders f LEFT JOIN dms_folders p ON p.id = f.parent_id `

func scanFolder(row pgx.Row) (models.Folder, error) {
	var f models.Folder
	err := row.Scan(&f.ID, &f.Name, &f.ParentID, &f.ParentName, &f.Description, &f.CreatedBy, &f.CreatedAt, &f.FileCount, &f.FolderCount)
	return f, err
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ListFolders returns one app's folders, by name.
func (r *Repository) ListFolders(app string) ([]models.Folder, error) {
	if r.pool == nil {
		return nil, errFoldersNeedDB
	}
	return queryAll(r.bg(), r.pool, func(row pgx.CollectableRow) (models.Folder, error) {
		return scanFolder(row)
	}, `SELECT `+folderCols+folderFrom+`WHERE f.app=$1 ORDER BY lower(f.name), f.id`, app)
}

// GetFolder returns a folder of the given app; another app's reads as not found.
func (r *Repository) GetFolder(app, id string) (models.Folder, error) {
	if r.pool == nil {
		return models.Folder{}, errFoldersNeedDB
	}
	f, err := scanFolder(r.pool.QueryRow(r.bg(), `SELECT `+folderCols+folderFrom+`WHERE f.app=$1 AND f.id=$2`, app, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

func (r *Repository) CreateFolder(app, name, parentID, description, by string) (models.Folder, error) {
	if r.pool == nil {
		return models.Folder{}, errFoldersNeedDB
	}
	name = strings.TrimSpace(name)
	if app == "" || name == "" {
		return models.Folder{}, ErrInvalidInput
	}
	ctx := r.bg()
	if parentID != "" {
		if _, err := r.GetFolder(app, parentID); err != nil {
			return models.Folder{}, err
		}
	}
	id, err := r.pgNextID(ctx, "FLD")
	if err != nil {
		return models.Folder{}, err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO dms_folders (id, app, name, parent_id, description, created_by)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,$6)`, id, app, name, parentID, strings.TrimSpace(description), by)
	if isUnique(err) {
		return models.Folder{}, conflictf("A folder with this name already exists here.")
	}
	if err != nil {
		return models.Folder{}, err
	}
	return r.GetFolder(app, id)
}

// FolderPatch: nil leaves a field as it is; ParentID "" moves to the top level.
type FolderPatch struct {
	Name        *string
	Description *string
	ParentID    *string
}

// UpdateFolder renames or moves a folder. No file moves: files name the folder by id.
func (r *Repository) UpdateFolder(app, id string, p FolderPatch) (models.Folder, error) {
	if r.pool == nil {
		return models.Folder{}, errFoldersNeedDB
	}
	cur, err := r.GetFolder(app, id)
	if err != nil {
		return cur, err
	}
	name, desc, parent := cur.Name, cur.Description, cur.ParentID
	if p.Name != nil {
		if name = strings.TrimSpace(*p.Name); name == "" {
			return cur, ErrInvalidInput
		}
	}
	if p.Description != nil {
		desc = strings.TrimSpace(*p.Description)
	}
	ctx := r.bg()
	if p.ParentID != nil && *p.ParentID != cur.ParentID {
		parent = *p.ParentID
		if parent != "" {
			if _, err := r.GetFolder(app, parent); err != nil {
				return cur, err
			}
			// A folder cannot go inside itself or anything below it.
			var below bool
			if err := r.pool.QueryRow(ctx, `
				WITH RECURSIVE up AS (
					SELECT id, parent_id FROM dms_folders WHERE id = $1
					UNION ALL
					SELECT f.id, f.parent_id FROM dms_folders f JOIN up ON f.id = up.parent_id)
				SELECT EXISTS (SELECT 1 FROM up WHERE id = $2)`, parent, id).Scan(&below); err != nil {
				return cur, err
			}
			if below {
				return cur, conflictf("A folder cannot be moved into itself.")
			}
		}
	}
	_, err = r.pool.Exec(ctx, `
		UPDATE dms_folders SET name=$3, description=$4, parent_id=NULLIF($5,'') WHERE app=$1 AND id=$2`,
		app, id, name, desc, parent)
	if isUnique(err) {
		return cur, conflictf("A folder with this name already exists here.")
	}
	if err != nil {
		return cur, err
	}
	return r.GetFolder(app, id)
}

// DeleteFolder removes an empty folder; one holding files or folders is refused.
func (r *Repository) DeleteFolder(app, id string) error {
	if r.pool == nil {
		return errFoldersNeedDB
	}
	f, err := r.GetFolder(app, id)
	if err != nil {
		return err
	}
	if f.FileCount > 0 || f.FolderCount > 0 {
		return conflictf("This folder is not empty. Move or remove what is in it first.")
	}
	_, err = r.pool.Exec(r.bg(), `DELETE FROM dms_folders WHERE app=$1 AND id=$2`, app, id)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23503" { // filled in the meantime
		return conflictf("This folder is not empty. Move or remove what is in it first.")
	}
	return err
}

// ListAttachmentsIn is ListAttachments limited to a folder ("none" = no folder).
func (r *Repository) ListAttachmentsIn(app, ownerType, ownerID, folder string) ([]models.Attachment, error) {
	if r.pool == nil {
		return r.mem.listAttachments(app, ownerType, ownerID), nil
	}
	return r.pgListAttachmentsIn(r.bg(), app, ownerType, ownerID, folder)
}

// MoveAttachment puts one of the app's files in a folder of the same app, or
// out of any folder when folderID is "".
func (r *Repository) MoveAttachment(app, id, folderID string) (models.Attachment, error) {
	if r.pool == nil {
		return models.Attachment{}, errFoldersNeedDB
	}
	a, err := r.GetAttachment(id)
	if err != nil {
		return a, err
	}
	if a.App != app {
		return models.Attachment{}, ErrNotFound
	}
	if folderID != "" {
		if _, err := r.GetFolder(app, folderID); err != nil {
			return models.Attachment{}, err
		}
	}
	if _, err := r.pool.Exec(r.bg(), `UPDATE dms_attachments SET folder_id=NULLIF($2,'') WHERE id=$1`, id, folderID); err != nil {
		return models.Attachment{}, err
	}
	return r.GetAttachment(id)
}

// FolderExists reports whether the app has a folder with this id.
func (r *Repository) FolderExists(app, id string) (bool, error) {
	if r.pool == nil {
		return false, errFoldersNeedDB
	}
	if _, err := r.GetFolder(app, id); errors.Is(err, ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

