package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iag/dms/backend/internal/models"
)

// queryAll runs a read and scans every row. The first failure — the query, a
// row that does not scan, or the iteration — is returned, so a database
// outage or a table behind on migrations reads as an error, never as an
// empty list that looks like real data.
func queryAll[T any](ctx context.Context, pool *pgxpool.Pool, scan func(pgx.CollectableRow) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// pageOf paginates a list read, passing its error through.
func pageOf[T any](all []T, err error, opts ListOpts) ([]T, int, error) {
	if err != nil {
		return nil, 0, err
	}
	items, total := paginate(all, opts)
	return items, total, nil
}

func (r *Repository) pgListDistributors(ctx context.Context, opts ListOpts) ([]models.Distributor, int, error) {
	opts = defaultLimit(opts)
	q := `SELECT id, name, tier, region, manager, outlets, sell_in_rate, revenue_ugx, status, onboarded_at,
		       finance_customer_code, sales_owner
		FROM dms_distributors WHERE ($1 = '' OR status = $1)
		AND ($2 = '' OR id ILIKE '%'||$2||'%' OR name ILIKE '%'||$2||'%' OR region ILIKE '%'||$2||'%')
		ORDER BY revenue_ugx DESC`
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Distributor, error) {
		var d models.Distributor
		var onboarded *time.Time
		err := row.Scan(&d.ID, &d.Name, &d.Tier, &d.Region, &d.Manager, &d.Outlets, &d.SellInRate, &d.RevenueUGX, &d.Status, &onboarded,
			&d.FinanceCustomerCode, &d.SalesOwner)
		if onboarded != nil {
			d.OnboardedAt = *onboarded
		}
		return d, err
	}, q, opts.Status, opts.Q)
	return pageOf(all, err, opts)
}

func (r *Repository) pgCreateDistributor(ctx context.Context, in models.DistributorInput) (models.Distributor, error) {
	id, err := r.pgNextID(ctx, "D")
	if err != nil {
		return models.Distributor{}, err
	}
	d := models.Distributor{ID: id, Name: in.Name, Tier: in.Tier, Region: in.Region, Manager: in.Manager, Status: in.Status, OnboardedAt: now(),
		FinanceCustomerCode: in.FinanceCustomerCode, SalesOwner: in.SalesOwner}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO dms_distributors (id, name, tier, region, manager, status, onboarded_at, finance_customer_code, sales_owner)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, d.ID, d.Name, d.Tier, d.Region, d.Manager, d.Status, d.OnboardedAt, d.FinanceCustomerCode, d.SalesOwner)
	return d, financeCodeTaken(err)
}

func (r *Repository) pgGetDistributor(ctx context.Context, id string) (models.Distributor, error) {
	var d models.Distributor
	var onboarded *time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, tier, region, manager, outlets, sell_in_rate, revenue_ugx, status, onboarded_at,
		       finance_customer_code, sales_owner
		FROM dms_distributors WHERE id = $1`, id).Scan(
		&d.ID, &d.Name, &d.Tier, &d.Region, &d.Manager, &d.Outlets, &d.SellInRate, &d.RevenueUGX, &d.Status, &onboarded,
		&d.FinanceCustomerCode, &d.SalesOwner)
	if err != nil {
		if err == pgx.ErrNoRows {
			return d, ErrNotFound
		}
		return d, err
	}
	if onboarded != nil {
		d.OnboardedAt = *onboarded
	}
	return d, nil
}

// outletColumns is the SELECT list every outlet read shares, so a column added
// in a migration is picked up by list, get and patch alike.
const outletColumns = `id, name, address, channel, distributor_id, beat_id, qtd_value_ugx, frequency, score, status, lat, lng,
		contact, phone, radius_m, credit_limit_ugx, payment_terms, price_list, segment, volume_tier, kyc_status,
		to_char(license_expiry,'YYYY-MM-DD'), notes, outstanding_ugx, attrs, finance_customer_code`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanOutlet(row rowScanner) (models.Outlet, error) {
	var o models.Outlet
	var lat, lng *float64
	var licenseExpiry *string
	var attrs []byte
	err := row.Scan(&o.ID, &o.Name, &o.Address, &o.Channel, &o.DistributorID, &o.BeatID,
		&o.QTDValueUGX, &o.Frequency, &o.Score, &o.Status, &lat, &lng,
		&o.Contact, &o.Phone, &o.RadiusM, &o.CreditLimitUGX, &o.PaymentTerms, &o.PriceList, &o.Segment,
		&o.VolumeTier, &o.KYCStatus, &licenseExpiry, &o.Notes, &o.OutstandingUGX, &attrs, &o.FinanceCustomerCode)
	if err != nil {
		return o, err
	}
	if lat != nil {
		o.Lat = *lat
	}
	if lng != nil {
		o.Lng = *lng
	}
	if licenseExpiry != nil {
		o.LicenseExpiry = *licenseExpiry
	}
	o.Attrs = map[string]any{}
	if len(attrs) > 0 {
		_ = json.Unmarshal(attrs, &o.Attrs)
	}
	return o, nil
}

func (r *Repository) pgListOutlets(ctx context.Context, opts ListOpts) ([]models.Outlet, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Outlet, error) { return scanOutlet(row) }, `
		SELECT `+outletColumns+`
		FROM dms_outlets
		WHERE ($1 = '' OR channel ILIKE $1)
		  AND ($2 = '' OR distributor_id = $2)
		  AND ($3 = '' OR beat_id = $3)
		  AND ($4 = '' OR status = $4)
		  AND ($5 = '' OR id ILIKE '%'||$5||'%' OR name ILIKE '%'||$5||'%')
		ORDER BY qtd_value_ugx DESC`, opts.Channel, opts.DistributorID, opts.BeatID, opts.Status, opts.Q)
	return pageOf(all, err, opts)
}

func (r *Repository) pgGetOutlet(ctx context.Context, id string) (models.Outlet, error) {
	o, err := scanOutlet(r.pool.QueryRow(ctx, `SELECT `+outletColumns+` FROM dms_outlets WHERE id = $1`, id))
	if err == pgx.ErrNoRows {
		return o, ErrNotFound
	}
	return o, err
}

// pgBeatExists guards beat_id, which carries no FK: a name typed into a
// picker must not persist as an id no beat has. A failed lookup is an error,
// not "no such beat", so an outage is not reported to the user as a bad id.
func (r *Repository) pgBeatExists(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return true, nil
	}
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dms_beats WHERE id = $1)`, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("check beat %q: %w", id, err)
	}
	return exists, nil
}

func (r *Repository) pgCreateOutlet(ctx context.Context, in models.OutletInput) (models.Outlet, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dms_distributors WHERE id = $1)`, in.DistributorID).Scan(&exists); err != nil {
		return models.Outlet{}, err
	}
	if !exists {
		return models.Outlet{}, fmt.Errorf("%w: distributor %q not found", ErrInvalidInput, in.DistributorID)
	}
	if ok, err := r.pgBeatExists(ctx, in.BeatID); err != nil {
		return models.Outlet{}, err
	} else if !ok {
		return models.Outlet{}, fmt.Errorf("%w: beat %q not found", ErrInvalidInput, in.BeatID)
	}
	id, err := r.pgNextID(ctx, "OUT")
	if err != nil {
		return models.Outlet{}, err
	}
	o := outletFromInput(id, in)
	attrs, _ := json.Marshal(o.Attrs)
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO dms_outlets (id, name, address, channel, distributor_id, beat_id, lat, lng, status, score, frequency,
			contact, phone, radius_m, credit_limit_ugx, payment_terms, price_list, segment, volume_tier, kyc_status,
			license_expiry, notes, attrs, finance_customer_code)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,NULLIF($21,'')::date,$22,$23,$24)`,
		o.ID, o.Name, o.Address, o.Channel, o.DistributorID, o.BeatID, o.Lat, o.Lng, o.Status, o.Score, o.Frequency,
		o.Contact, o.Phone, o.RadiusM, o.CreditLimitUGX, o.PaymentTerms, o.PriceList, o.Segment, o.VolumeTier, o.KYCStatus,
		o.LicenseExpiry, o.Notes, attrs, o.FinanceCustomerCode); err != nil {
		return models.Outlet{}, err
	}
	// The alert is a side note on the dashboard; the outlet is already saved,
	// so a failed alert is logged rather than failing the create.
	if _, err := r.pool.Exec(ctx, `INSERT INTO dms_alerts (id, kind, title, detail) VALUES ($1,'outlet',$2,$3)`,
		uuid.NewString(), "Outlet activated · "+id, in.Name); err != nil {
		slog.ErrorContext(ctx, "dms: outlet alert not recorded", "outlet", id, "err", err)
	}
	return o, nil
}

func (r *Repository) pgListOrders(ctx context.Context, opts ListOpts) ([]models.Order, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Order, error) {
		var o models.Order
		err := row.Scan(&o.ID, &o.OutletID, &o.OutletName, &o.DistributorID, &o.RepID, &o.Status, &o.AmountUGX, &o.Currency, &o.CreatedAt, &o.UpdatedAt)
		return o, err
	}, `
		SELECT id, outlet_id, outlet_name, distributor_id, rep_id, status, amount_ugx, currency, created_at, updated_at
		FROM dms_orders
		WHERE ($1 = '' OR status = $1) AND ($2 = '' OR distributor_id = $2)
		ORDER BY updated_at DESC`, opts.Status, opts.DistributorID)
	return pageOf(all, err, opts)
}

func (r *Repository) pgGetOrder(ctx context.Context, id string) (models.Order, error) {
	var o models.Order
	err := r.pool.QueryRow(ctx, `
		SELECT id, outlet_id, outlet_name, distributor_id, rep_id, status, amount_ugx, currency, created_at, updated_at
		FROM dms_orders WHERE id = $1`, id).Scan(
		&o.ID, &o.OutletID, &o.OutletName, &o.DistributorID, &o.RepID, &o.Status, &o.AmountUGX, &o.Currency, &o.CreatedAt, &o.UpdatedAt)
	if err == pgx.ErrNoRows {
		return o, ErrNotFound
	}
	return o, err
}

func (r *Repository) pgCreateOrder(ctx context.Context, in models.OrderInput) (models.Order, error) {
	outletName := ""
	if err := r.pool.QueryRow(ctx, `SELECT name FROM dms_outlets WHERE id = $1`, in.OutletID).Scan(&outletName); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return models.Order{}, err
	}
	id, err := r.pgNextID(ctx, "SO")
	if err != nil {
		return models.Order{}, err
	}
	ts := now()
	o := models.Order{
		ID: id, OutletID: in.OutletID, OutletName: outletName, DistributorID: in.DistributorID,
		RepID: in.RepID, Status: "draft", AmountUGX: in.AmountUGX, Currency: "UGX", CreatedAt: ts, UpdatedAt: ts,
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO dms_orders (id, outlet_id, outlet_name, distributor_id, rep_id, status, amount_ugx, currency, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`,
		o.ID, o.OutletID, o.OutletName, o.DistributorID, o.RepID, o.Status, o.AmountUGX, o.Currency, ts); err != nil {
		return models.Order{}, err
	}
	return o, nil
}

func (r *Repository) pgUpdateOrderStatus(ctx context.Context, id, status string) (models.Order, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE dms_orders SET status = $2, updated_at = NOW() WHERE id = $1`, id, status)
	if err != nil {
		return models.Order{}, err
	}
	if tag.RowsAffected() == 0 {
		return models.Order{}, ErrNotFound
	}
	return r.pgGetOrder(ctx, id)
}

func (r *Repository) pgOrdersBoard(ctx context.Context) (map[string][]models.Order, error) {
	items, _, err := r.pgListOrders(ctx, ListOpts{Limit: 500})
	if err != nil {
		return nil, err
	}
	board := map[string][]models.Order{
		"draft": {}, "submitted": {}, "picking": {}, "delivery": {}, "delivered": {},
	}
	for _, o := range items {
		key := o.Status
		if _, ok := board[key]; !ok {
			key = "submitted"
		}
		board[key] = append(board[key], o)
	}
	return board, nil
}

func (r *Repository) pgBeatOutletIDs(ctx context.Context, beatID string) ([]string, error) {
	all, err := queryAll(ctx, r.pool, pgx.RowTo[string], `
		SELECT outlet_id FROM dms_beat_outlets WHERE beat_id = $1 ORDER BY seq, outlet_id`, beatID)
	if err != nil {
		return nil, fmt.Errorf("beat %s outlets: %w", beatID, err)
	}
	var ids []string
	for _, id := range all {
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// withBeatOutlets fills a beat's outlet ids and, when the beat has no stop
// count of its own, counts them.
func (r *Repository) withBeatOutlets(ctx context.Context, b *models.Beat) error {
	ids, err := r.pgBeatOutletIDs(ctx, b.ID)
	if err != nil {
		return err
	}
	b.OutletIDs = ids
	if b.StopCount == 0 && len(ids) > 0 {
		b.StopCount = len(ids)
	}
	return nil
}

func (r *Repository) pgListBeats(ctx context.Context, opts ListOpts) ([]models.Beat, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Beat, error) {
		var b models.Beat
		err := row.Scan(&b.ID, &b.Name, &b.RepID, &b.RepName, &b.StopCount, &b.DistanceKm, &b.Status, &b.Progress)
		return b, err
	}, `
		SELECT id, name, rep_id, rep_name, stop_count, distance_km, status, progress FROM dms_beats
		WHERE ($1 = '' OR rep_id = $1) ORDER BY name`, opts.RepID)
	if err != nil {
		return nil, 0, err
	}
	// Outlet ids are read after the beats are collected, so the beat query's
	// connection is back in the pool before the per-beat reads start.
	for i := range all {
		if err := r.withBeatOutlets(ctx, &all[i]); err != nil {
			return nil, 0, err
		}
	}
	return pageOf(all, nil, opts)
}

func (r *Repository) pgGetBeat(ctx context.Context, id string) (models.Beat, error) {
	var b models.Beat
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, rep_id, rep_name, stop_count, distance_km, status, progress FROM dms_beats WHERE id = $1`, id).
		Scan(&b.ID, &b.Name, &b.RepID, &b.RepName, &b.StopCount, &b.DistanceKm, &b.Status, &b.Progress)
	if err == pgx.ErrNoRows {
		return b, ErrNotFound
	}
	if err != nil {
		return b, err
	}
	if err := r.withBeatOutlets(ctx, &b); err != nil {
		return b, err
	}
	return b, nil
}

func (r *Repository) pgListReps(ctx context.Context, opts ListOpts) ([]models.FieldRep, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.FieldRep, error) {
		var rep models.FieldRep
		err := row.Scan(&rep.ID, &rep.Name, &rep.BeatID, &rep.Region, &rep.Level, &rep.Status)
		return rep, err
	}, `
		SELECT id, name, beat_id, region, level, status FROM dms_field_reps
		WHERE ($1 = '' OR status = $1) ORDER BY name`, opts.Status)
	return pageOf(all, err, opts)
}

func (r *Repository) pgListCheckIns(ctx context.Context, opts ListOpts) ([]models.CheckIn, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.CheckIn, error) {
		var c models.CheckIn
		err := row.Scan(&c.ID, &c.RepID, &c.OutletID, &c.Lat, &c.Lng, &c.ArrivedAt, &c.Status)
		return c, err
	}, `
		SELECT id, rep_id, outlet_id, lat, lng, arrived_at, status FROM dms_check_ins
		WHERE ($1 = '' OR rep_id = $1) AND ($2 = '' OR outlet_id = $2) ORDER BY arrived_at DESC`, opts.RepID, opts.OutletID)
	return pageOf(all, err, opts)
}

func (r *Repository) pgCreateCheckIn(ctx context.Context, in models.CheckInInput) (models.CheckIn, error) {
	ci := models.CheckIn{
		ID: uuid.NewString(), RepID: in.RepID, OutletID: in.OutletID,
		Lat: in.Lat, Lng: in.Lng, ArrivedAt: now(), Status: "active",
	}
	// The check-in and the rep's clocked-in status are saved together or not at all.
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO dms_check_ins (id, rep_id, outlet_id, lat, lng, arrived_at, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, ci.ID, ci.RepID, ci.OutletID, ci.Lat, ci.Lng, ci.ArrivedAt, ci.Status); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE dms_field_reps SET status = 'clocked_in' WHERE id = $1`, in.RepID)
		return err
	})
	if err != nil {
		return models.CheckIn{}, err
	}
	return ci, nil
}

func (r *Repository) pgCreateVisitReport(ctx context.Context, in models.VisitReportInput) (models.VisitReport, error) {
	v := models.VisitReport{
		ID: uuid.NewString(), RepID: in.RepID, OutletID: in.OutletID,
		Outcome: in.Outcome, Notes: in.Notes, Lat: in.Lat, Lng: in.Lng, CreatedAt: now(),
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO dms_visit_reports (id, rep_id, outlet_id, outcome, notes, lat, lng, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		v.ID, v.RepID, v.OutletID, v.Outcome, v.Notes, v.Lat, v.Lng, v.CreatedAt); err != nil {
		return models.VisitReport{}, err
	}
	return v, nil
}

func (r *Repository) pgListPromotions(ctx context.Context, opts ListOpts) ([]models.Promotion, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Promotion, error) {
		var p models.Promotion
		err := row.Scan(&p.ID, &p.Name, &p.SKU, &p.ROI, &p.Status, &p.Outlets)
		return p, err
	}, `SELECT id, name, sku, roi, status, outlets FROM dms_promotions ORDER BY roi DESC`)
	return pageOf(all, err, opts)
}

func (r *Repository) pgListClaims(ctx context.Context, opts ListOpts) ([]models.Claim, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Claim, error) {
		var c models.Claim
		err := row.Scan(&c.ID, &c.OutletID, &c.Type, &c.Status, &c.AmountUGX, &c.CreatedAt)
		return c, err
	}, `
		SELECT id, outlet_id, claim_type, status, amount_ugx, created_at FROM dms_claims
		WHERE ($1 = '' OR status = $1) ORDER BY created_at DESC`, opts.Status)
	return pageOf(all, err, opts)
}

func (r *Repository) pgListDispatches(ctx context.Context, opts ListOpts) ([]models.Dispatch, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Dispatch, error) {
		var d models.Dispatch
		err := row.Scan(&d.ID, &d.TruckID, &d.Driver, &d.Status, &d.ETA, &d.UpdatedAt)
		return d, err
	}, `SELECT id, truck_id, driver, status, eta, updated_at FROM dms_dispatches ORDER BY updated_at DESC`)
	if err != nil {
		return nil, 0, err
	}
	for i := range all {
		ids, err := r.pgDispatchOrderIDs(ctx, all[i].ID)
		if err != nil {
			return nil, 0, err
		}
		all[i].OrderIDs = ids
	}
	return pageOf(all, nil, opts)
}

func (r *Repository) pgListStock(ctx context.Context, opts ListOpts) ([]models.StockPosition, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.StockPosition, error) {
		var s models.StockPosition
		err := row.Scan(&s.DistributorID, &s.SKU, &s.CoverDays, &s.Qty, &s.Status)
		return s, err
	}, `
		SELECT distributor_id, sku, cover_days, qty, status FROM dms_stock_positions
		WHERE ($1 = '' OR distributor_id = $1)`, opts.DistributorID)
	return pageOf(all, err, opts)
}

func (r *Repository) pgListSKUs(ctx context.Context, opts ListOpts) ([]models.SKU, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.SKU, error) {
		var s models.SKU
		err := row.Scan(&s.Code, &s.Name, &s.CoverDays, &s.QtyOnHand, &s.Warehouse, &s.SCAScore)
		return s, err
	}, `
		SELECT code, name, cover_days, qty_on_hand, warehouse, sca_score FROM dms_skus
		WHERE ($1 = '' OR code ILIKE '%'||$1||'%' OR name ILIKE '%'||$1||'%')
		ORDER BY code`, opts.Q)
	return pageOf(all, err, opts)
}

func (r *Repository) pgListInvoices(ctx context.Context, opts ListOpts) ([]models.Invoice, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Invoice, error) {
		var inv models.Invoice
		err := row.Scan(&inv.ID, &inv.DistributorID, &inv.Distributor, &inv.AmountUGX, &inv.DueDate, &inv.Status, &inv.OrderID)
		return inv, err
	}, `
		SELECT id, distributor_id, distributor_name, amount_ugx, due_date, status, COALESCE(order_id,'')
		FROM dms_invoices
		WHERE ($1 = '' OR status = $1) AND ($2 = '' OR distributor_id = $2)
		ORDER BY due_date`, opts.Status, opts.DistributorID)
	return pageOf(all, err, opts)
}

func (r *Repository) pgCreateInvoice(ctx context.Context, in models.InvoiceInput) (models.Invoice, error) {
	name := ""
	if err := r.pool.QueryRow(ctx, `SELECT name FROM dms_distributors WHERE id = $1`, in.DistributorID).Scan(&name); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return models.Invoice{}, err
	}
	id, err := r.pgNextID(ctx, "INV")
	if err != nil {
		return models.Invoice{}, err
	}
	due := in.DueDate
	if due.IsZero() {
		due = time.Now().UTC().AddDate(0, 1, 0)
	}
	inv := models.Invoice{
		ID: id, DistributorID: in.DistributorID, Distributor: name,
		AmountUGX: in.AmountUGX, DueDate: due, Status: "open", OrderID: in.OrderID,
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO dms_invoices (id, distributor_id, distributor_name, amount_ugx, due_date, status, order_id)
		VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''))`,
		inv.ID, inv.DistributorID, inv.Distributor, inv.AmountUGX, inv.DueDate, inv.Status, inv.OrderID); err != nil {
		return models.Invoice{}, err
	}
	return inv, nil
}

func (r *Repository) pgListPricing(ctx context.Context) ([]models.PricingTemplate, error) {
	return queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.PricingTemplate, error) {
		var p models.PricingTemplate
		err := row.Scan(&p.ID, &p.Name, &p.Channel, &p.Version, &p.Currency, &p.Status)
		return p, err
	}, `SELECT id, name, channel, version, currency, COALESCE(status,'approved') FROM dms_pricing_templates ORDER BY id`)
}

func (r *Repository) pgListReports(ctx context.Context) ([]models.ReportTemplate, error) {
	return queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.ReportTemplate, error) {
		var rt models.ReportTemplate
		err := row.Scan(&rt.ID, &rt.Name, &rt.DataSource, &rt.Schedule)
		return rt, err
	}, `SELECT id, name, data_source, schedule FROM dms_report_templates ORDER BY id`)
}

func (r *Repository) pgListExecution(ctx context.Context, opts ListOpts) ([]models.ExecutionTask, int, error) {
	opts = defaultLimit(opts)
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.ExecutionTask, error) {
		var t models.ExecutionTask
		err := row.Scan(&t.ID, &t.OutletID, &t.Type, &t.Status, &t.Detail)
		return t, err
	}, `SELECT id, outlet_id, task_type, status, detail FROM dms_execution_tasks ORDER BY id`)
	return pageOf(all, err, opts)
}

// pgFinanceSummary reads the four figures in one statement. A failed read is
// returned: before, each sum ignored its error and an outage showed as a
// zero balance. An empty invoice table is still a genuine zero (COALESCE).
func (r *Repository) pgFinanceSummary(ctx context.Context) (models.FinanceSummary, error) {
	var s models.FinanceSummary
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_ugx) FILTER (WHERE status <> 'paid'), 0),
		       COALESCE(SUM(amount_ugx) FILTER (WHERE status = 'overdue'), 0),
		       COALESCE(SUM(amount_ugx) FILTER (WHERE status = 'paid'), 0),
		       COALESCE(AVG(GREATEST(0, CURRENT_DATE - due_date)) FILTER (WHERE status IN ('open', 'overdue')), 0)
		FROM dms_invoices`).Scan(&s.ARBalanceUGX, &s.OverdueUGX, &s.CollectedUGX, &s.DSODays)
	if err != nil {
		return models.FinanceSummary{}, fmt.Errorf("finance summary: %w", err)
	}
	return s, nil
}

func (r *Repository) pgSearch(ctx context.Context, q string, limit int) ([]models.SearchResult, error) {
	if limit <= 0 {
		limit = 18
	}
	var out []models.SearchResult
	if q == "" {
		for _, p := range pagesCatalog() {
			if len(out) >= limit {
				break
			}
			out = append(out, models.SearchResult{Kind: "page", Label: p.Title, Sub: "Module", Page: p.ID})
		}
		return out, nil
	}
	outlets, _, err := r.pgListOutlets(ctx, ListOpts{Q: q, Limit: limit})
	if err != nil {
		return nil, err
	}
	for _, o := range outlets {
		out = append(out, models.SearchResult{Kind: "outlet", Label: o.Name, Sub: o.ID + " · " + o.Channel, Page: "outlets", ID: o.ID})
	}
	if len(out) >= limit {
		return out[:limit], nil
	}
	dists, _, err := r.pgListDistributors(ctx, ListOpts{Q: q, Limit: limit})
	if err != nil {
		return nil, err
	}
	for _, d := range dists {
		out = append(out, models.SearchResult{Kind: "distrib", Label: d.Name, Sub: d.ID + " · " + d.Region, Page: "network", ID: d.ID})
	}
	return out, nil
}

// dbtx is what pgNextID and the transactional writes need from either the
// pool or an open transaction.
type dbtx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// pgNextID mints the next readable id for prefix (OUT-00012, SO-00340, ...)
// from dms_id_counters. The upsert is one statement, so concurrent callers
// each get their own number. A failure is returned, never papered over: it
// used to fall back to "<prefix>-<8 hex>", which saved records under odd ids
// and hid that the counter had broken.
func (r *Repository) pgNextID(ctx context.Context, prefix string) (string, error) {
	return pgNextIDOn(ctx, r.pool, prefix)
}

// pgNextIDOn is pgNextID on a given pool or transaction, so an id can be
// taken in the same transaction as the insert that uses it.
func pgNextIDOn(ctx context.Context, q dbtx, prefix string) (string, error) {
	var n int64
	err := q.QueryRow(ctx, `
		INSERT INTO dms_id_counters (prefix, next_value) VALUES ($1, 2)
		ON CONFLICT (prefix) DO UPDATE SET next_value = dms_id_counters.next_value + 1
		RETURNING next_value - 1`, prefix).Scan(&n)
	if err != nil {
		return "", fmt.Errorf("next %s id: %w", prefix, err)
	}
	return fmt.Sprintf("%s-%05d", prefix, n), nil
}
