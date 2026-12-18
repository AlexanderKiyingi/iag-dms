package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// doc is what a typed-document table stores: an id plus the three key columns
// (status, outlet, ref) the service filters on. Everything else is JSON.
type doc interface {
	DocID() string
	DocKeys() (status, outletID, refID string)
}

// docExtra is a document whose table carries key columns beyond the shared
// three (column name → value). Insert and update write them; a list can
// filter on them through DocFilter.Extra.
type docExtra interface {
	DocExtraKeys() map[string]string
}

// DocFilter is the query surface a typed-document list supports. Extra is an
// exact-match filter on a document's extra key columns (column → value); the
// column names come from code, never from the request.
type DocFilter struct {
	Status   string
	OutletID string
	RefID    string
	Extra    map[string]string
	Limit    int
	Offset   int
}

// extraKeys is a row's extra key columns, sorted by name so the SQL is stable.
func extraKeys(row any) ([]string, []string) {
	x, ok := row.(docExtra)
	if !ok {
		return nil, nil
	}
	m := x.DocExtraKeys()
	cols := make([]string, 0, len(m))
	for c := range m {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	vals := make([]string, len(cols))
	for i, c := range cols {
		vals[i] = m[c]
	}
	return cols, vals
}

// matchesExtra reports whether a row's extra key columns equal every
// non-empty value in the filter. A row without extra keys matches only an
// empty filter.
func matchesExtra(row any, want map[string]string) bool {
	var have map[string]string
	if x, ok := row.(docExtra); ok {
		have = x.DocExtraKeys()
	}
	for c, v := range want {
		if v != "" && have[c] != v {
			return false
		}
	}
	return true
}

// docTable persists one document type. With a pool it is a Postgres table of
// (id, status, outlet_id, ref_id, doc JSONB); without one it is an in-memory
// map. Both keep insertion order so a list reads newest-first either way.
type docTable[T doc] struct {
	table string
	pool  *pgxpool.Pool

	mu    sync.RWMutex
	rows  map[string]T
	order []string
	seq   int
}

func newDocTable[T doc](pool *pgxpool.Pool, table string) *docTable[T] {
	return &docTable[T]{table: table, pool: pool, rows: map[string]T{}}
}

func (d *docTable[T]) list(ctx context.Context, f DocFilter) ([]T, int, error) {
	if f.Limit <= 0 {
		f.Limit = 500
	}
	if d.pool == nil {
		d.mu.RLock()
		defer d.mu.RUnlock()
		var all []T
		for i := len(d.order) - 1; i >= 0; i-- {
			row := d.rows[d.order[i]]
			status, outlet, ref := row.DocKeys()
			if (f.Status != "" && status != f.Status) || (f.OutletID != "" && outlet != f.OutletID) || (f.RefID != "" && ref != f.RefID) {
				continue
			}
			if !matchesExtra(row, f.Extra) {
				continue
			}
			all = append(all, row)
		}
		items, total := paginate(all, ListOpts{Limit: f.Limit, Offset: f.Offset})
		return items, total, nil
	}
	where := `($1 = '' OR status = $1) AND ($2 = '' OR outlet_id = $2) AND ($3 = '' OR ref_id = $3)`
	args := []any{f.Status, f.OutletID, f.RefID}
	extraCols := make([]string, 0, len(f.Extra))
	for c, v := range f.Extra {
		if v != "" {
			extraCols = append(extraCols, c)
		}
	}
	sort.Strings(extraCols)
	for _, c := range extraCols {
		args = append(args, f.Extra[c])
		where += fmt.Sprintf(" AND %s = $%d", c, len(args))
	}
	rows, err := d.pool.Query(ctx, fmt.Sprintf(`
		SELECT doc FROM %s
		WHERE %s
		ORDER BY created_at DESC, id DESC`, d.table, where), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list %s: %w", d.table, err)
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (T, error) {
		var row T
		var raw []byte
		if err := r.Scan(&raw); err != nil {
			return row, err
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return row, fmt.Errorf("decode %s row: %w", d.table, err)
		}
		return row, nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list %s: %w", d.table, err)
	}
	items, total := paginate(all, ListOpts{Limit: f.Limit, Offset: f.Offset})
	return items, total, nil
}

func (d *docTable[T]) get(ctx context.Context, id string) (T, error) {
	var zero T
	if d.pool == nil {
		d.mu.RLock()
		defer d.mu.RUnlock()
		row, ok := d.rows[id]
		if !ok {
			return zero, ErrNotFound
		}
		return row, nil
	}
	var raw []byte
	if err := d.pool.QueryRow(ctx, fmt.Sprintf(`SELECT doc FROM %s WHERE id = $1`, d.table), id).Scan(&raw); err != nil {
		// Only a missing row is "not found"; a failed read is an error, so an
		// outage is not reported to the user as a record that does not exist.
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, ErrNotFound
		}
		return zero, fmt.Errorf("get %s %s: %w", d.table, id, err)
	}
	var row T
	if err := json.Unmarshal(raw, &row); err != nil {
		return zero, err
	}
	return row, nil
}

func (d *docTable[T]) insert(ctx context.Context, row T) error {
	status, outlet, ref := row.DocKeys()
	if d.pool == nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.rows[row.DocID()] = row
		d.order = append(d.order, row.DocID())
		return nil
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	cols := "id, status, outlet_id, ref_id, doc"
	marks := "$1,$2,$3,$4,$5"
	args := []any{row.DocID(), status, outlet, ref, raw}
	xc, xv := extraKeys(row)
	for i, c := range xc {
		args = append(args, xv[i])
		cols += ", " + c
		marks += fmt.Sprintf(",$%d", len(args))
	}
	_, err = d.pool.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (%s) VALUES (%s)`, d.table, cols, marks), args...)
	return err
}

func (d *docTable[T]) update(ctx context.Context, row T) error {
	status, outlet, ref := row.DocKeys()
	if d.pool == nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		if _, ok := d.rows[row.DocID()]; !ok {
			return ErrNotFound
		}
		d.rows[row.DocID()] = row
		return nil
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	set := []string{"status=$2", "outlet_id=$3", "ref_id=$4", "doc=$5"}
	args := []any{row.DocID(), status, outlet, ref, raw}
	xc, xv := extraKeys(row)
	for i, c := range xc {
		args = append(args, xv[i])
		set = append(set, fmt.Sprintf("%s=$%d", c, len(args)))
	}
	tag, err := d.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET %s, updated_at=NOW() WHERE id=$1`, d.table, strings.Join(set, ", ")), args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *docTable[T]) delete(ctx context.Context, id string) error {
	if d.pool == nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		if _, ok := d.rows[id]; !ok {
			return ErrNotFound
		}
		delete(d.rows, id)
		for i, v := range d.order {
			if v == id {
				d.order = append(d.order[:i], d.order[i+1:]...)
				break
			}
		}
		return nil
	}
	tag, err := d.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id=$1`, d.table), id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// nextID mints a prefixed sequential id — the Postgres counter table when
// there is a pool, a per-table counter otherwise.
func (d *docTable[T]) nextID(ctx context.Context, r *Repository, prefix string) (string, error) {
	if d.pool != nil {
		return r.pgNextID(ctx, prefix)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seq++
	return fmt.Sprintf("%s-%05d", prefix, d.seq), nil
}

// sortByExpiry orders batches nearest-expiry first (FEFO); blanks last.
func sortByExpiry[T any](items []T, expiry func(T) string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := expiry(items[i]), expiry(items[j])
		if a == "" {
			return false
		}
		if b == "" {
			return true
		}
		return a < b
	})
}
