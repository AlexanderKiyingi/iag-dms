package store

import (
	"context"
	"errors"
	"fmt"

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
		INSERT INTO dms_attachments (id, owner_type, owner_id, app, filename, content_type, size_bytes, storage_key, uploaded_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		a.ID, a.OwnerType, a.OwnerID, a.App, a.Filename, a.ContentType, a.Size, a.StorageKey, a.UploadedBy, a.CreatedAt)
	return a, err
}

func (r *Repository) pgGetAttachment(ctx context.Context, id string) (models.Attachment, error) {
	var a models.Attachment
	err := r.pool.QueryRow(ctx, `
		SELECT id, owner_type, owner_id, app, filename, content_type, size_bytes, storage_key, uploaded_by, created_at
		FROM dms_attachments WHERE id=$1`, id).
		Scan(&a.ID, &a.OwnerType, &a.OwnerID, &a.App, &a.Filename, &a.ContentType, &a.Size, &a.StorageKey, &a.UploadedBy, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

func (r *Repository) pgListAttachments(ctx context.Context, app, ownerType, ownerID string) ([]models.Attachment, error) {
	return queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Attachment, error) {
		var a models.Attachment
		err := row.Scan(&a.ID, &a.OwnerType, &a.OwnerID, &a.App, &a.Filename, &a.ContentType, &a.Size, &a.StorageKey, &a.UploadedBy, &a.CreatedAt)
		return a, err
	}, `
		SELECT id, owner_type, owner_id, app, filename, content_type, size_bytes, storage_key, uploaded_by, created_at
		FROM dms_attachments
		WHERE ($1='' OR app=$1) AND ($2='' OR owner_type=$2) AND ($3='' OR owner_id=$3)
		ORDER BY created_at DESC`, app, ownerType, ownerID)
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
