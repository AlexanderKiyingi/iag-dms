package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	platformdb "github.com/alvor-technologies/iag-platform-go/db"
)

// Repository persists DMS data in Postgres when pool is set; otherwise in-memory (local UI dev).
type Repository struct {
	pool *pgxpool.Pool
	mem  *memoryState
	// sec is built lazily by secondary(); see secondary.go.
	sec *Secondary
	// tax reads Finance's tax codes and product tax codes; see sales_tax.go.
	tax TaxSource
	// salesMem holds the settings and Finance log in memory mode.
	salesMem salesMemory
	// apiAudit batches dms_api_audit rows; nil in memory mode. See audit.go.
	apiAudit *platformdb.BatchWriter
}

func New(pool *pgxpool.Pool) *Repository {
	r := &Repository{pool: pool}
	if pool == nil {
		r.mem = newMemoryState()
	} else {
		r.apiAudit = newAPIAuditWriter(pool)
	}
	return r
}

func (r *Repository) Ping(ctx context.Context) error {
	if r.pool == nil {
		return nil
	}
	return r.pool.Ping(ctx)
}

func (r *Repository) IsEmpty(ctx context.Context) (bool, error) {
	if r.pool == nil {
		return r.mem.isEmpty(), nil
	}
	var n int
	err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM dms_distributors`).Scan(&n)
	return n == 0, err
}
