package store

import (
	"errors"
	"strings"

	"github.com/iag/dms/backend/internal/models"
	"github.com/jackc/pgx/v5/pgconn"
)

// financeCodeTaken turns the one-distributor-per-Finance-customer index into
// a conflict the caller can show, rather than a failed write.
func financeCodeTaken(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "dms_distributors_finance_customer_uidx" {
		return conflictf("that Finance customer is already linked to another distributor")
	}
	return err
}

// PatchDistributor edits a distributor. Only the fields the patch names change.
func (r *Repository) PatchDistributor(id string, patch models.DistributorPatch) (models.Distributor, error) {
	if patch.Name != nil && strings.TrimSpace(*patch.Name) == "" {
		return models.Distributor{}, invalid("a distributor needs a name")
	}
	if patch.SalesOwner != nil {
		owner, err := salesOwner(*patch.SalesOwner)
		if err != nil {
			return models.Distributor{}, err
		}
		patch.SalesOwner = &owner
	}
	if patch.Status != nil {
		s := lower(*patch.Status)
		patch.Status = &s
	}
	if r.pool == nil {
		return r.mem.patchDistributor(id, patch)
	}
	ctx := r.bg()
	d, err := r.pgGetDistributor(ctx, id)
	if err != nil {
		return d, err
	}
	patch.Apply(&d)
	tag, err := r.pool.Exec(ctx, `
		UPDATE dms_distributors SET name=$2, tier=$3, region=$4, manager=$5, status=$6, finance_customer_code=$7, sales_owner=$8
		WHERE id=$1`, d.ID, d.Name, d.Tier, d.Region, d.Manager, d.Status, d.FinanceCustomerCode, d.SalesOwner)
	if err != nil {
		return models.Distributor{}, financeCodeTaken(err)
	}
	if tag.RowsAffected() == 0 {
		return models.Distributor{}, ErrNotFound
	}
	return d, nil
}

func (m *memoryState) patchDistributor(id string, patch models.DistributorPatch) (models.Distributor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i, d := range m.distributors {
		if d.ID == id {
			idx = i
		}
	}
	if idx < 0 {
		return models.Distributor{}, ErrNotFound
	}
	next := m.distributors[idx]
	patch.Apply(&next)
	if code := next.FinanceCustomerCode; code != "" {
		for i, d := range m.distributors {
			if i != idx && d.FinanceCustomerCode == code {
				return models.Distributor{}, conflictf("that Finance customer is already linked to another distributor")
			}
		}
	}
	m.distributors[idx] = next
	return next, nil
}
