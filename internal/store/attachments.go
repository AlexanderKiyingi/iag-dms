package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/iag/dms/backend/internal/models"
)

func (r *Repository) CreateAttachment(a models.Attachment) (models.Attachment, error) {
	if r.pool != nil {
		return r.pgCreateAttachment(r.bg(), a)
	}
	return r.mem.createAttachment(a)
}

func (r *Repository) GetAttachment(id string) (models.Attachment, error) {
	if r.pool != nil {
		return r.pgGetAttachment(r.bg(), id)
	}
	return r.mem.getAttachment(id)
}

// ListAttachments lists attachments, newest first. An empty filter matches
// anything, so app "" lists every app's files: callers limited to one app must
// pass it.
func (r *Repository) ListAttachments(app, ownerType, ownerID string) ([]models.Attachment, error) {
	if r.pool != nil {
		return r.pgListAttachments(r.bg(), app, ownerType, ownerID)
	}
	return r.mem.listAttachments(app, ownerType, ownerID), nil
}

func (r *Repository) pgCreateAttachment(ctx context.Context, a models.Attachment) (models.Attachment, error) {
	if a.ID == "" {
		id, err := r.pgNextID(ctx, "ATT")
		if err != nil {
			return models.Attachment{}, err
		}
		a.ID = id
	}
	a.CreatedAt = now()
	_, err := r.pool.Exec(ctx, `
		INSERT INTO dms_attachments (id, owner_type, owner_id, app, filename, content_type, size_bytes, storage_key, uploaded_by, created_at, folder_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,''))`,
		a.ID, a.OwnerType, a.OwnerID, a.App, a.Filename, a.ContentType, a.Size, a.StorageKey, a.UploadedBy, a.CreatedAt, a.FolderID)
	return a, err
}

func (r *Repository) pgGetAttachment(ctx context.Context, id string) (models.Attachment, error) {
	var a models.Attachment
	err := r.pool.QueryRow(ctx, `
		SELECT `+attachmentCols+`
		FROM dms_attachments a LEFT JOIN dms_folders f ON f.id = a.folder_id WHERE a.id=$1`, id).
		Scan(attachmentDest(&a)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

const attachmentCols = `a.id, a.owner_type, a.owner_id, a.app, a.filename, a.content_type, a.size_bytes, a.storage_key,
	a.uploaded_by, a.created_at, COALESCE(a.folder_id,''), COALESCE(f.name,'')`

func attachmentDest(a *models.Attachment) []any {
	return []any{&a.ID, &a.OwnerType, &a.OwnerID, &a.App, &a.Filename, &a.ContentType, &a.Size, &a.StorageKey,
		&a.UploadedBy, &a.CreatedAt, &a.FolderID, &a.FolderName}
}

func (r *Repository) pgListAttachments(ctx context.Context, app, ownerType, ownerID string) ([]models.Attachment, error) {
	return r.pgListAttachmentsIn(ctx, app, ownerType, ownerID, "")
}

// pgListAttachmentsIn also filters by folder: "" = any, "none" = in no folder.
func (r *Repository) pgListAttachmentsIn(ctx context.Context, app, ownerType, ownerID, folder string) ([]models.Attachment, error) {
	return queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Attachment, error) {
		var a models.Attachment
		err := row.Scan(attachmentDest(&a)...)
		return a, err
	}, `
		SELECT `+attachmentCols+`
		FROM dms_attachments a LEFT JOIN dms_folders f ON f.id = a.folder_id
		WHERE ($1='' OR a.app=$1) AND ($2='' OR a.owner_type=$2) AND ($3='' OR a.owner_id=$3)
		  AND ($4='' OR ($4='none' AND a.folder_id IS NULL) OR a.folder_id=$4)
		ORDER BY a.created_at DESC`, app, ownerType, ownerID, folder)
}

func (m *memoryState) createAttachment(a models.Attachment) (models.Attachment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ID == "" {
		a.ID = fmt.Sprintf("ATT-%05d", 1+len(m.attachments))
	}
	a.CreatedAt = now()
	m.attachments = append(m.attachments, a)
	return a, nil
}

func (m *memoryState) getAttachment(id string) (models.Attachment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.attachments {
		if a.ID == id {
			return a, nil
		}
	}
	return models.Attachment{}, ErrNotFound
}

func (m *memoryState) listAttachments(app, ownerType, ownerID string) []models.Attachment {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []models.Attachment
	for _, a := range m.attachments {
		if app != "" && a.App != app {
			continue
		}
		if ownerType != "" && a.OwnerType != ownerType {
			continue
		}
		if ownerID != "" && a.OwnerID != ownerID {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Owner ids that mean "no saved record holds this file". A file uploaded while a
// form is open waits under "pending-…"; one taken off a record keeps the
// record's id behind "removed-", so where it came from is not lost.
const (
	pendingOwnerPrefix = "pending-"
	removedOwnerPrefix = "removed-"
)

// LinkAttachments ties files to a saved record and lets go of others, then
// returns the record's files, oldest first. It is one transaction: either every
// named file is tied or nothing changes.
//
// Only files of the given app count, and only files no other record holds can be
// tied (ErrConflict otherwise), so one record cannot take another's file. No
// file is deleted. Removing one the record does not hold is not an error: it is
// already what the caller asked for.
func (r *Repository) LinkAttachments(app, ownerType, ownerID string, add, remove []string) ([]models.Attachment, error) {
	if app == "" || ownerType == "" || ownerID == "" {
		return nil, ErrInvalidInput
	}
	add, remove = uniqueIDs(add), uniqueIDs(remove)
	if r.pool != nil {
		return r.pgLinkAttachments(r.bg(), app, ownerType, ownerID, add, remove)
	}
	return r.mem.linkAttachments(app, ownerType, ownerID, add, remove)
}

func (r *Repository) pgLinkAttachments(ctx context.Context, app, ownerType, ownerID string, add, remove []string) ([]models.Attachment, error) {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if len(remove) > 0 {
			if _, err := tx.Exec(ctx, `
				UPDATE dms_attachments SET owner_id = $5 || owner_id
				WHERE app=$1 AND owner_type=$2 AND owner_id=$3 AND id = ANY($4)`,
				app, ownerType, ownerID, remove, removedOwnerPrefix); err != nil {
				return err
			}
		}
		if len(add) == 0 {
			return nil
		}
		tag, err := tx.Exec(ctx, `
			UPDATE dms_attachments SET owner_type=$2, owner_id=$3
			WHERE app=$1 AND id = ANY($4)
			  AND (owner_id = '' OR starts_with(owner_id, $5) OR starts_with(owner_id, $6)
			       OR (owner_type=$2 AND owner_id=$3))`,
			app, ownerType, ownerID, add, pendingOwnerPrefix, removedOwnerPrefix)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(add)) {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	items, err := r.pgListAttachments(ctx, app, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	slices.Reverse(items)
	return items, nil
}

func (m *memoryState) linkAttachments(app, ownerType, ownerID string, add, remove []string) ([]models.Attachment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := slices.Clone(m.attachments)
	tied := 0
	for i := range next {
		a := &next[i]
		if a.App != app {
			continue
		}
		held := a.OwnerType == ownerType && a.OwnerID == ownerID
		if held && slices.Contains(remove, a.ID) {
			a.OwnerID, held = removedOwnerPrefix+a.OwnerID, false
		}
		free := a.OwnerID == "" || strings.HasPrefix(a.OwnerID, pendingOwnerPrefix) || strings.HasPrefix(a.OwnerID, removedOwnerPrefix)
		if slices.Contains(add, a.ID) && (held || free) {
			a.OwnerType, a.OwnerID = ownerType, ownerID
			tied++
		}
	}
	if tied != len(add) {
		return nil, ErrConflict
	}
	m.attachments = next
	var out []models.Attachment
	for _, a := range next {
		if a.App == app && a.OwnerType == ownerType && a.OwnerID == ownerID {
			out = append(out, a)
		}
	}
	return out, nil
}

// uniqueIDs drops blanks and repeats, keeping order.
func uniqueIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
