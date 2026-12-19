package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/iag/dms/backend/internal/models"
)

func (r *Repository) pgPatchOutlet(ctx context.Context, id string, patch models.OutletPatch) (models.Outlet, error) {
	o, err := r.pgGetOutlet(ctx, id)
	if err != nil {
		return o, err
	}
	if patch.BeatID != nil {
		if ok, err := r.pgBeatExists(ctx, *patch.BeatID); err != nil {
			return models.Outlet{}, err
		} else if !ok {
			return models.Outlet{}, fmt.Errorf("%w: beat %q not found", ErrInvalidInput, *patch.BeatID)
		}
	}
	patch.Apply(&o)
	attrs, _ := json.Marshal(o.Attrs)
	tag, err := r.pool.Exec(ctx, `
		UPDATE dms_outlets SET name=$2, address=$3, channel=$4, beat_id=$5, status=$6, score=$7, frequency=$8,
			lat=$9, lng=$10, contact=$11, phone=$12, radius_m=$13, credit_limit_ugx=$14, payment_terms=$15,
			price_list=$16, segment=$17, volume_tier=$18, kyc_status=$19, license_expiry=NULLIF($20,'')::date,
			notes=$21, attrs=$22, finance_customer_code=$23
		WHERE id=$1`,
		o.ID, o.Name, o.Address, o.Channel, o.BeatID, o.Status, o.Score, o.Frequency,
		o.Lat, o.Lng, o.Contact, o.Phone, o.RadiusM, o.CreditLimitUGX, o.PaymentTerms,
		o.PriceList, o.Segment, o.VolumeTier, o.KYCStatus, o.LicenseExpiry, o.Notes, attrs, o.FinanceCustomerCode)
	if err != nil {
		return models.Outlet{}, err
	}
	if tag.RowsAffected() == 0 {
		return models.Outlet{}, ErrNotFound
	}
	return o, nil
}

func (r *Repository) pgGetInvoice(ctx context.Context, id string) (models.Invoice, error) {
	var inv models.Invoice
	err := r.pool.QueryRow(ctx, `
		SELECT id, distributor_id, distributor_name, amount_ugx, due_date, status, COALESCE(order_id,''),
		       COALESCE(efris_status,''), COALESCE(ura_receipt,''), COALESCE(document_url,'')
		FROM dms_invoices WHERE id = $1`, id).Scan(
		&inv.ID, &inv.DistributorID, &inv.Distributor, &inv.AmountUGX, &inv.DueDate, &inv.Status, &inv.OrderID,
		&inv.EFRISStatus, &inv.URAReceipt, &inv.DocumentURL)
	if err == pgx.ErrNoRows {
		return inv, ErrNotFound
	}
	return inv, err
}

// SetInvoiceEFRIS records fiscalisation status + URA receipt on an invoice.
func (r *Repository) SetInvoiceEFRIS(id, status, receipt string) (models.Invoice, error) {
	if r.pool != nil {
		tag, err := r.pool.Exec(r.bg(), `UPDATE dms_invoices SET efris_status=$2, ura_receipt=$3 WHERE id=$1`, id, status, receipt)
		if err != nil {
			return models.Invoice{}, err
		}
		if tag.RowsAffected() == 0 {
			return models.Invoice{}, ErrNotFound
		}
		return r.pgGetInvoice(r.bg(), id)
	}
	return r.mem.setInvoiceEFRIS(id, status, receipt)
}

// SetInvoiceDocument records the generated document URL on an invoice.
func (r *Repository) SetInvoiceDocument(id, url string) error {
	if r.pool != nil {
		_, err := r.pool.Exec(r.bg(), `UPDATE dms_invoices SET document_url=$2 WHERE id=$1`, id, url)
		return err
	}
	return r.mem.setInvoiceDocument(id, url)
}

func (r *Repository) pgListVisitReports(ctx context.Context, opts ListOpts) ([]models.VisitReport, int, error) {
	opts = defaultLimit(opts)
	q := `SELECT id, rep_id, outlet_id, outcome, notes, lat, lng, created_at FROM dms_visit_reports WHERE ($1 = '' OR rep_id = $1) AND ($2 = '' OR outlet_id = $2) ORDER BY created_at DESC`
	all, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.VisitReport, error) {
		var v models.VisitReport
		err := row.Scan(&v.ID, &v.RepID, &v.OutletID, &v.Outcome, &v.Notes, &v.Lat, &v.Lng, &v.CreatedAt)
		return v, err
	}, q, opts.RepID, opts.OutletID)
	return pageOf(all, err, opts)
}

func (r *Repository) pgCompleteCheckIn(ctx context.Context, id string) (models.CheckIn, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE dms_check_ins SET status = 'completed' WHERE id = $1`, id)
	if err != nil {
		return models.CheckIn{}, err
	}
	if tag.RowsAffected() == 0 {
		return models.CheckIn{}, ErrNotFound
	}
	var ci models.CheckIn
	err = r.pool.QueryRow(ctx, `
		SELECT id, rep_id, outlet_id, lat, lng, arrived_at, status FROM dms_check_ins WHERE id = $1`, id).
		Scan(&ci.ID, &ci.RepID, &ci.OutletID, &ci.Lat, &ci.Lng, &ci.ArrivedAt, &ci.Status)
	if err != nil {
		return ci, err
	}
	if _, err := r.pool.Exec(ctx, `UPDATE dms_field_reps SET status = 'active' WHERE id = $1 AND status = 'clocked_in'`, ci.RepID); err != nil {
		return ci, err
	}
	return ci, nil
}

func (r *Repository) pgCreateClaim(ctx context.Context, in models.ClaimInput) (models.Claim, error) {
	id, err := r.pgNextID(ctx, "CLM")
	if err != nil {
		return models.Claim{}, err
	}
	c := models.Claim{
		ID: id, OutletID: in.OutletID, Type: in.Type,
		Status: "open", AmountUGX: in.AmountUGX, CreatedAt: now(),
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO dms_claims (id, outlet_id, claim_type, status, amount_ugx, created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`,
		c.ID, c.OutletID, c.Type, c.Status, c.AmountUGX, c.CreatedAt); err != nil {
		return models.Claim{}, err
	}
	return c, nil
}

func (r *Repository) pgCreatePromotion(ctx context.Context, in models.PromotionInput) (models.Promotion, error) {
	id, err := r.pgNextID(ctx, "TPM")
	if err != nil {
		return models.Promotion{}, err
	}
	roi := in.ROI
	if roi == 0 {
		roi = 2.0
	}
	p := models.Promotion{
		ID: id, Name: in.Name, SKU: in.SKU, ROI: roi, Status: "active", Outlets: in.Outlets,
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO dms_promotions (id, name, sku, roi, status, outlets) VALUES ($1,$2,$3,$4,$5,$6)`,
		p.ID, p.Name, p.SKU, p.ROI, p.Status, p.Outlets); err != nil {
		return models.Promotion{}, err
	}
	return p, nil
}

func (r *Repository) pgCreateDispatch(ctx context.Context, in models.DispatchInput) (models.Dispatch, error) {
	eta := in.ETA
	if eta == "" {
		eta = "< 6h"
	}
	d := models.Dispatch{
		TruckID: in.TruckID, Driver: in.Driver,
		OrderIDs: in.OrderIDs, Status: "planned", ETA: eta, UpdatedAt: now(),
	}
	// The id, the dispatch and its order links are saved together or not at
	// all: a half-written dispatch with some of its orders missing would send
	// a truck out short.
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		id, err := pgNextIDOn(ctx, tx, "DXP")
		if err != nil {
			return err
		}
		d.ID = id
		if _, err := tx.Exec(ctx, `INSERT INTO dms_dispatches (id, truck_id, driver, status, eta, updated_at) VALUES ($1,$2,$3,$4,$5,$6)`,
			d.ID, d.TruckID, d.Driver, d.Status, d.ETA, d.UpdatedAt); err != nil {
			return err
		}
		for _, oid := range in.OrderIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO dms_dispatch_orders (dispatch_id, order_id) VALUES ($1,$2)`, d.ID, oid); err != nil {
				return fmt.Errorf("link order %s: %w", oid, err)
			}
		}
		return nil
	})
	if err != nil {
		return models.Dispatch{}, err
	}
	return d, nil
}

// ---- Generic deletes -------------------------------------------------------

func (r *Repository) pgDelete(ctx context.Context, table, id string) error {
	tag, err := r.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id=$1`, table), id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// outletHistory lists every table whose rows record trade or field work at an
// outlet. The first five hold a foreign key (a delete would fail with a raw
// constraint error); the secondary-sales tables hold outlet_id as plain text
// and would be silently orphaned.
var outletHistory = []struct{ table, label string }{
	{"dms_orders", "order"},
	{"dms_check_ins", "check-in"},
	{"dms_visit_reports", "visit report"},
	{"dms_claims", "claim"},
	{"dms_execution_tasks", "execution task"},
	{"dms_secondary_invoices", "secondary invoice"},
	{"dms_collections", "collection"},
	{"dms_outlet_returns", "return"},
	{"dms_damage_claims", "damage claim"},
}

// pgDeleteOutlet removes an outlet only when nothing has happened at it and
// CRM does not point at it (crm_ref). Otherwise it refuses with ErrConflict
// and says to set the outlet inactive: shared records are deactivated, not
// deleted, once they are used. The row lock keeps a new order from landing
// between the check and the delete.
func (r *Repository) pgDeleteOutlet(ctx context.Context, id string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var crmRef string
	err = tx.QueryRow(ctx,
		`SELECT COALESCE(crm_ref, '') FROM dms_outlets WHERE id=$1 FOR UPDATE`, id).Scan(&crmRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var used []string
	for _, h := range outletHistory {
		var n int
		if err := tx.QueryRow(ctx,
			fmt.Sprintf(`SELECT count(*) FROM %s WHERE outlet_id=$1`, h.table), id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			used = append(used, countNoun(n, h.label))
		}
	}
	if reason := outletDeleteRefusal(used, strings.TrimSpace(crmRef) != ""); reason != "" {
		return conflictf("%s", reason)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM dms_beat_outlets WHERE outlet_id=$1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM dms_outlets WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func countNoun(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// outletDeleteRefusal words why an outlet cannot be deleted, or returns ""
// when it can.
func outletDeleteRefusal(used []string, crmLinked bool) string {
	if len(used) == 0 && !crmLinked {
		return ""
	}
	var what string
	switch {
	case len(used) > 0 && crmLinked:
		what = "has " + joinAnd(used) + " and is linked to a CRM customer"
	case crmLinked:
		what = "is linked to a CRM customer"
	default:
		what = "has " + joinAnd(used)
	}
	return "This outlet " + what + "; set its status to inactive instead of deleting it"
}

func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func (r *Repository) pgDeleteOrder(ctx context.Context, id string) error {
	return r.pgDelete(ctx, "dms_orders", id)
}

func (r *Repository) pgDeleteCheckIn(ctx context.Context, id string) error {
	return r.pgDelete(ctx, "dms_check_ins", id)
}

func (r *Repository) pgDeletePromotion(ctx context.Context, id string) error {
	return r.pgDelete(ctx, "dms_promotions", id)
}

func (r *Repository) pgDeleteClaim(ctx context.Context, id string) error {
	return r.pgDelete(ctx, "dms_claims", id)
}

func (r *Repository) pgDeleteDispatch(ctx context.Context, id string) error {
	// dms_dispatch_orders.dispatch_id is ON DELETE CASCADE, so the order
	// links go with the dispatch in the same statement.
	return r.pgDelete(ctx, "dms_dispatches", id)
}

func (r *Repository) pgDeleteInvoice(ctx context.Context, id string) error {
	return r.pgDelete(ctx, "dms_invoices", id)
}

// ---- Generic patches -------------------------------------------------------

func (r *Repository) pgPatchPromotion(ctx context.Context, id string, patch models.PromotionPatch) (models.Promotion, error) {
	var p models.Promotion
	err := r.pool.QueryRow(ctx, `SELECT id, name, sku, roi, status, outlets FROM dms_promotions WHERE id=$1`, id).
		Scan(&p.ID, &p.Name, &p.SKU, &p.ROI, &p.Status, &p.Outlets)
	if err == pgx.ErrNoRows {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if patch.Name != "" {
		p.Name = patch.Name
	}
	if patch.SKU != "" {
		p.SKU = patch.SKU
	}
	if patch.Status != "" {
		p.Status = patch.Status
	}
	if patch.ROI != nil {
		p.ROI = *patch.ROI
	}
	if patch.Outlets != nil {
		p.Outlets = *patch.Outlets
	}
	_, err = r.pool.Exec(ctx, `UPDATE dms_promotions SET name=$2, sku=$3, roi=$4, status=$5, outlets=$6 WHERE id=$1`,
		p.ID, p.Name, p.SKU, p.ROI, p.Status, p.Outlets)
	return p, err
}

func (r *Repository) pgPatchClaim(ctx context.Context, id string, patch models.ClaimPatch) (models.Claim, error) {
	var c models.Claim
	err := r.pool.QueryRow(ctx, `SELECT id, outlet_id, claim_type, status, amount_ugx, created_at FROM dms_claims WHERE id=$1`, id).
		Scan(&c.ID, &c.OutletID, &c.Type, &c.Status, &c.AmountUGX, &c.CreatedAt)
	if err == pgx.ErrNoRows {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if patch.Type != "" {
		c.Type = patch.Type
	}
	if patch.Status != "" {
		c.Status = patch.Status
	}
	if patch.AmountUGX != nil {
		c.AmountUGX = *patch.AmountUGX
	}
	_, err = r.pool.Exec(ctx, `UPDATE dms_claims SET claim_type=$2, status=$3, amount_ugx=$4 WHERE id=$1`,
		c.ID, c.Type, c.Status, c.AmountUGX)
	return c, err
}

func (r *Repository) pgPatchDispatch(ctx context.Context, id string, patch models.DispatchPatch) (models.Dispatch, error) {
	var d models.Dispatch
	err := r.pool.QueryRow(ctx, `SELECT id, truck_id, driver, status, eta, updated_at FROM dms_dispatches WHERE id=$1`, id).
		Scan(&d.ID, &d.TruckID, &d.Driver, &d.Status, &d.ETA, &d.UpdatedAt)
	if err == pgx.ErrNoRows {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if patch.TruckID != "" {
		d.TruckID = patch.TruckID
	}
	if patch.Driver != "" {
		d.Driver = patch.Driver
	}
	if patch.Status != "" {
		d.Status = patch.Status
	}
	if patch.ETA != "" {
		d.ETA = patch.ETA
	}
	d.UpdatedAt = now()
	_, err = r.pool.Exec(ctx, `UPDATE dms_dispatches SET truck_id=$2, driver=$3, status=$4, eta=$5, updated_at=$6 WHERE id=$1`,
		d.ID, d.TruckID, d.Driver, d.Status, d.ETA, d.UpdatedAt)
	if err != nil {
		return d, err
	}
	d.OrderIDs, err = r.pgDispatchOrderIDs(ctx, d.ID)
	return d, err
}

func (r *Repository) pgDispatchOrderIDs(ctx context.Context, dispatchID string) ([]string, error) {
	ids, err := queryAll(ctx, r.pool, pgx.RowTo[string], `SELECT order_id FROM dms_dispatch_orders WHERE dispatch_id=$1`, dispatchID)
	if err != nil {
		return nil, fmt.Errorf("dispatch %s orders: %w", dispatchID, err)
	}
	return ids, nil
}

func (r *Repository) pgPatchInvoice(ctx context.Context, id string, patch models.InvoicePatch) (models.Invoice, error) {
	inv, err := r.pgGetInvoice(ctx, id)
	if err != nil {
		return inv, err
	}
	if patch.AmountUGX != nil {
		inv.AmountUGX = *patch.AmountUGX
	}
	if patch.Status != "" {
		inv.Status = patch.Status
	}
	if patch.DueDate != nil {
		inv.DueDate = *patch.DueDate
	}
	_, err = r.pool.Exec(ctx, `UPDATE dms_invoices SET amount_ugx=$2, status=$3, due_date=$4 WHERE id=$1`,
		inv.ID, inv.AmountUGX, inv.Status, inv.DueDate)
	return inv, err
}

func (r *Repository) pgRunReport(ctx context.Context, in models.ReportRunInput) (models.ReportRun, error) {
	name := strings.TrimSpace(in.Name)
	page := "outlets"
	if name == "" && in.TemplateID != "" {
		if err := r.pool.QueryRow(ctx, `SELECT name, data_source FROM dms_report_templates WHERE id = $1`, in.TemplateID).Scan(&name, &page); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return models.ReportRun{}, err
		}
	}
	if name == "" {
		name = "Custom report"
	}
	if page == "" {
		page = "outlets"
	}
	jobID := uuid.NewString()
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO dms_report_jobs (id, name, template_id, status, email_to, created_at)
		VALUES ($1,$2,$3,'running',$4,NOW())
	`, jobID, name, in.TemplateID, in.EmailTo); err != nil {
		return models.ReportRun{}, fmt.Errorf("record report job: %w", err)
	}
	payload, err := r.pgExportPage(ctx, page, "json")
	if err != nil {
		return models.ReportRun{}, fmt.Errorf("report %s rows: %w", jobID, err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return models.ReportRun{}, fmt.Errorf("encode report %s: %w", jobID, err)
	}
	if _, err := r.pool.Exec(ctx, `
		UPDATE dms_report_jobs
		SET status = 'completed', row_count = $2, result = $3::jsonb, completed_at = NOW()
		WHERE id = $1
	`, jobID, payload.RowCount, raw); err != nil {
		return models.ReportRun{}, fmt.Errorf("save report %s: %w", jobID, err)
	}
	msg := fmt.Sprintf("Report generated (%d rows)", payload.RowCount)
	if strings.TrimSpace(in.EmailTo) != "" {
		// The handler dispatches the mail (a link to this run) once the job
		// row is written. This used to say delivery was "pending notifications
		// integration", which stopped being true when that dispatch was wired
		// and left operators believing nothing had been sent.
		msg += " — a link is being emailed to " + strings.TrimSpace(in.EmailTo)
	}
	return models.ReportRun{
		JobID: jobID, Name: name, Status: "completed",
		RowCount: payload.RowCount, Message: msg,
	}, nil
}

func (r *Repository) pgExportPage(ctx context.Context, page, format string) (models.ExportPayload, error) {
	if format == "" {
		format = "json"
	}
	rows, err := r.pgExportRows(ctx, page)
	if err != nil {
		return models.ExportPayload{}, err
	}
	return models.ExportPayload{
		Page: page, Format: format, GeneratedAt: now(),
		RowCount: len(rows), Rows: rows,
	}, nil
}

// pgExportRows is the rows of one exportable page. A failed read is an error,
// not an empty export that looks like a page with no records.
func (r *Repository) pgExportRows(ctx context.Context, page string) ([]map[string]any, error) {
	switch page {
	case "outlets":
		items, _, err := r.pgListOutlets(ctx, ListOpts{Limit: 5000})
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(items))
		for _, o := range items {
			out = append(out, map[string]any{"id": o.ID, "name": o.Name, "channel": o.Channel, "status": o.Status})
		}
		return out, nil
	case "orders":
		items, _, err := r.pgListOrders(ctx, ListOpts{Limit: 5000})
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(items))
		for _, o := range items {
			out = append(out, map[string]any{"id": o.ID, "outlet": o.OutletName, "status": o.Status, "amountUgx": o.AmountUGX})
		}
		return out, nil
	case "invoices":
		items, _, err := r.pgListInvoices(ctx, ListOpts{Limit: 5000})
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(items))
		for _, inv := range items {
			out = append(out, map[string]any{"id": inv.ID, "distributor": inv.Distributor, "amountUgx": inv.AmountUGX, "status": inv.Status})
		}
		return out, nil
	case "network":
		items, _, err := r.pgListDistributors(ctx, ListOpts{Limit: 5000})
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(items))
		for _, d := range items {
			out = append(out, map[string]any{"id": d.ID, "name": d.Name, "region": d.Region, "revenueUgx": d.RevenueUGX})
		}
		return out, nil
	default:
		return []map[string]any{{"page": page, "note": fmt.Sprintf("export snapshot for %s", page)}}, nil
	}
}
