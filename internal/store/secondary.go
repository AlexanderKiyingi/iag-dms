package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strings"

	"github.com/iag/dms/backend/internal/models"
)

// ErrConflict is a write the rules refuse: editing a confirmed amount,
// over-collecting an invoice, confirming an unexplained close.
var ErrConflict = errors.New("conflict")

// Secondary holds the eight typed-document tables of the secondary-sales
// desk. It is attached to Repository so the rules below can also read
// outlets and beats.
type Secondary struct {
	vanLoads *docTable[models.VanLoad]
	invoices *docTable[models.SecondaryInvoice]
	collects *docTable[models.Collection]
	returns  *docTable[models.OutletReturn]
	recons   *docTable[models.VanRecon]
	schemes  *docTable[models.Scheme]
	targets  *docTable[models.RepTarget]
	claims   *docTable[models.DamageClaim]
}

func (r *Repository) secondary() *Secondary {
	if r.sec == nil {
		r.sec = &Secondary{
			vanLoads: newDocTable[models.VanLoad](r.pool, "dms_van_loads"),
			invoices: newDocTable[models.SecondaryInvoice](r.pool, "dms_secondary_invoices"),
			collects: newDocTable[models.Collection](r.pool, "dms_collections"),
			returns:  newDocTable[models.OutletReturn](r.pool, "dms_outlet_returns"),
			recons:   newDocTable[models.VanRecon](r.pool, "dms_van_recons"),
			schemes:  newDocTable[models.Scheme](r.pool, "dms_schemes"),
			targets:  newDocTable[models.RepTarget](r.pool, "dms_rep_targets"),
			claims:   newDocTable[models.DamageClaim](r.pool, "dms_damage_claims"),
		}
	}
	return r.sec
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func lower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

var cashTerms = regexp.MustCompile(`(?i)cash|cod|immediate`)

func isCashTerms(terms string) bool { return cashTerms.MatchString(terms) }

func isConfirmedInvoice(status string) bool {
	switch lower(status) {
	case "invoiced", "paid", "confirmed":
		return true
	}
	return false
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, a...))
}

// missingRef reports a reference the request named that does not exist as
// invalid input. Any other failure to read it is returned as it is, so a
// database outage is not answered with "not found".
func missingRef(err error, format string, a ...any) error {
	if errors.Is(err, ErrNotFound) {
		return invalid(format, a...)
	}
	return err
}

func conflictf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, a...))
}

/* ───────────────────────────── van loads ───────────────────────────── */

func (r *Repository) ListVanLoads(f DocFilter) ([]models.VanLoad, int, error) {
	return r.secondary().vanLoads.list(r.bg(), f)
}

func (r *Repository) GetVanLoad(id string) (models.VanLoad, error) {
	return r.secondary().vanLoads.get(r.bg(), id)
}

// VanLoadTripFilter narrows a van-load list to the load holding one Fleet
// trip (exact match on fleet_trip_ref). An empty ref leaves the filter as is.
func VanLoadTripFilter(f DocFilter, fleetTripRef string) DocFilter {
	if ref := strings.TrimSpace(fleetTripRef); ref != "" {
		f.Extra = map[string]string{"fleet_trip_ref": ref}
	}
	return f
}

// maxFleetTripRef bounds the Fleet trip reference a van load keeps.
const maxFleetTripRef = 64

// normaliseVanLoad applies FEFO: batches are ordered nearest-expiry first and
// the headline batch/expiry is the first one when the caller left it blank.
// Multi-SKU loads use Lines; headline ItemID/Quantity roll up from them.
func normaliseVanLoad(v *models.VanLoad) error {
	v.SaleKind = "primary"
	v.PostingClass = "internal-transfer"
	v.FleetTripRef = strings.TrimSpace(v.FleetTripRef)
	if len(v.FleetTripRef) > maxFleetTripRef {
		return invalid("the Fleet trip reference is longer than %d characters", maxFleetTripRef)
	}
	if v.Status == "" {
		v.Status = "loaded"
	}
	v.Status = lower(v.Status)

	if len(v.Lines) > 0 {
		var total float64
		for i := range v.Lines {
			line := &v.Lines[i]
			line.ItemID = strings.TrimSpace(line.ItemID)
			if line.ItemID == "" {
				return invalid("each van-load line needs an item")
			}
			sortByExpiry(line.Batches, func(b models.VanLoadBatch) string { return b.ExpiryDate })
			if len(line.Batches) > 0 {
				var lineQty float64
				for _, b := range line.Batches {
					lineQty += b.Quantity
				}
				if line.Quantity <= 0 {
					line.Quantity = lineQty
				}
				if line.Batch == "" {
					line.Batch = line.Batches[0].Batch
					line.ExpiryDate = line.Batches[0].ExpiryDate
				}
			}
			if line.Quantity <= 0 {
				return invalid("van-load line %s needs a quantity", line.ItemID)
			}
			line.Quantity = round2(line.Quantity)
			total += line.Quantity
		}
		v.Quantity = round2(total)
		if v.ItemID == "" {
			v.ItemID = v.Lines[0].ItemID
		}
		if v.Batch == "" {
			v.Batch = v.Lines[0].Batch
			v.ExpiryDate = v.Lines[0].ExpiryDate
		}
		return nil
	}

	if v.Quantity <= 0 && len(v.Batches) == 0 {
		return invalid("a van load needs a quantity")
	}
	sortByExpiry(v.Batches, func(b models.VanLoadBatch) string { return b.ExpiryDate })
	if len(v.Batches) > 0 {
		var total float64
		for _, b := range v.Batches {
			total += b.Quantity
		}
		if v.Quantity <= 0 {
			v.Quantity = total
		}
		if v.Batch == "" {
			v.Batch = v.Batches[0].Batch
			v.ExpiryDate = v.Batches[0].ExpiryDate
		}
	}
	v.Quantity = round2(v.Quantity)
	return nil
}

func (r *Repository) CreateVanLoad(in models.VanLoad) (models.VanLoad, error) {
	ctx := r.bg()
	s := r.secondary()
	if err := normaliseVanLoad(&in); err != nil {
		return models.VanLoad{}, err
	}
	if in.VehicleID == "" {
		return models.VanLoad{}, invalid("a van load needs a vehicle")
	}
	id, err := s.vanLoads.nextID(ctx, r, "VAN")
	if err != nil {
		return models.VanLoad{}, err
	}
	in.ID = id
	in.CreatedAt, in.UpdatedAt = now(), now()
	return in, s.vanLoads.insert(ctx, in)
}

// UpdateVanLoad replaces a van load with the body sent. The Fleet trip
// reference is the exception: when the body did not carry it (tripRefSent
// false) the stored one is kept, so an ordinary edit never drops the trip;
// sending it empty clears it.
func (r *Repository) UpdateVanLoad(id string, in models.VanLoad, tripRefSent bool) (models.VanLoad, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.vanLoads.get(ctx, id)
	if err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	if !tripRefSent {
		in.FleetTripRef = cur.FleetTripRef
	}
	if err := normaliseVanLoad(&in); err != nil {
		return cur, err
	}
	// Quantity on a load that already has invoices against it is history.
	if in.Quantity != cur.Quantity {
		sold, err := r.vanSold(ctx, id)
		if err != nil {
			return cur, err
		}
		if sold > 0 {
			return cur, conflictf("van load %s has %.2f sold against it; load a new van rather than editing this one", id, sold)
		}
	}
	return in, s.vanLoads.update(ctx, in)
}

func (r *Repository) DeleteVanLoad(id string) error {
	ctx := r.bg()
	sold, err := r.vanSold(ctx, id)
	if err != nil {
		return err
	}
	if sold > 0 {
		return conflictf("van load %s has invoices against it", id)
	}
	return r.secondary().vanLoads.delete(ctx, id)
}

// vanSold is the confirmed quantity invoiced against a van load.
func (r *Repository) vanSold(ctx context.Context, vanLoadID string) (float64, error) {
	rows, _, err := r.secondary().invoices.list(ctx, DocFilter{RefID: vanLoadID, Limit: 5000})
	if err != nil {
		return 0, err
	}
	var sold float64
	for _, inv := range rows {
		if isConfirmedInvoice(inv.Status) {
			sold += inv.Quantity
		}
	}
	return round2(sold), nil
}

// vanReturned is the quantity outlets have sent back onto a van load —
// goods that are on the van again, not goods handed back to the warehouse.
func (r *Repository) vanReturned(ctx context.Context, vanLoadID string) (float64, error) {
	rows, _, err := r.secondary().returns.list(ctx, DocFilter{Limit: 5000})
	if err != nil {
		return 0, err
	}
	var back float64
	for _, ret := range rows {
		if ret.VanLoadID == vanLoadID && lower(ret.Status) != "cancelled" {
			back += ret.Quantity
		}
	}
	return round2(back), nil
}

// VanOnHand is loaded − sold + outlet returns for one van load.
func (r *Repository) VanOnHand(vanLoadID string) (float64, error) {
	ctx := r.bg()
	load, err := r.secondary().vanLoads.get(ctx, vanLoadID)
	if err != nil {
		return 0, err
	}
	sold, err := r.vanSold(ctx, vanLoadID)
	if err != nil {
		return 0, err
	}
	back, err := r.vanReturned(ctx, vanLoadID)
	if err != nil {
		return 0, err
	}
	return round2(math.Max(0, load.Quantity-sold+back)), nil
}

/* ───────────────────────── secondary invoices ──────────────────────── */

func (r *Repository) ListSecondaryInvoices(f DocFilter) ([]models.SecondaryInvoice, int, error) {
	return r.secondary().invoices.list(r.bg(), f)
}

func (r *Repository) GetSecondaryInvoice(id string) (models.SecondaryInvoice, error) {
	return r.secondary().invoices.get(r.bg(), id)
}

// OutletOutstanding is the live receivable: the outstanding of every confirmed
// invoice for the outlet. Recomputed, never incremented, so it self-heals.
func (r *Repository) OutletOutstanding(outletID string) (float64, error) {
	rows, _, err := r.secondary().invoices.list(r.bg(), DocFilter{OutletID: outletID, Limit: 5000})
	if err != nil {
		return 0, err
	}
	var total float64
	for _, inv := range rows {
		if isConfirmedInvoice(inv.Status) {
			total += inv.OutstandingUGX
		}
	}
	return round2(total), nil
}

// invoiceOutstanding is amount − collections − credited returns, floored at 0.
func (r *Repository) invoiceOutstanding(ctx context.Context, inv models.SecondaryInvoice) (float64, error) {
	if !isConfirmedInvoice(inv.Status) {
		return 0, nil
	}
	s := r.secondary()
	paid := 0.0
	cols, _, err := s.collects.list(ctx, DocFilter{RefID: inv.ID, Limit: 5000})
	if err != nil {
		return 0, err
	}
	for _, c := range cols {
		if lower(c.Status) != "void" {
			paid += c.AmountUGX
		}
	}
	rets, _, err := s.returns.list(ctx, DocFilter{RefID: inv.ID, Limit: 5000})
	if err != nil {
		return 0, err
	}
	for _, ret := range rets {
		if lower(ret.Status) == "credited" {
			paid += ret.CreditAmountUGX
		}
	}
	return round2(math.Max(0, inv.AmountUGX-paid)), nil
}

// refreshInvoiceLogged is refreshInvoice for an invoice the request did not
// write itself (the invoice a collection or return used to point at, or one
// whose collection was just deleted). The request's own write is saved by
// then, so failing it would invite a duplicate on retry; the miss is logged
// instead, and the invoice is corrected on its next refresh.
func (r *Repository) refreshInvoiceLogged(ctx context.Context, id string) {
	if _, err := r.refreshInvoice(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(ctx, "dms: invoice balance not refreshed", "invoice", id, "err", err)
	}
}

// refreshInvoice recomputes an invoice's outstanding, flips it to paid when
// settled, and pushes the outlet's live balance to the outlet row.
func (r *Repository) refreshInvoice(ctx context.Context, id string) (models.SecondaryInvoice, error) {
	s := r.secondary()
	inv, err := s.invoices.get(ctx, id)
	if err != nil {
		return inv, err
	}
	if inv.OutstandingUGX, err = r.invoiceOutstanding(ctx, inv); err != nil {
		return inv, err
	}
	if inv.OutstandingUGX <= 0.009 && lower(inv.Status) == "invoiced" {
		inv.Status = "paid"
	} else if inv.OutstandingUGX > 0.009 && lower(inv.Status) == "paid" {
		inv.Status = "invoiced"
	}
	inv.UpdatedAt = now()
	if err := s.invoices.update(ctx, inv); err != nil {
		return inv, err
	}
	r.refreshOutletBalance(ctx, inv.OutletID)
	if inv.SchemeID != "" {
		r.refreshScheme(ctx, inv.SchemeID)
	}
	return inv, nil
}

func (r *Repository) refreshOutletBalance(ctx context.Context, outletID string) {
	if outletID == "" {
		return
	}
	// Like the write below, a failed read of the balance is logged: the write
	// that triggered the refresh is already saved.
	total, err := r.OutletOutstanding(outletID)
	if err != nil {
		slog.ErrorContext(ctx, "dms: outlet balance not refreshed", "outlet", outletID, "err", err)
		return
	}
	if r.pool != nil {
		// The outlet's balance is a cached roll-up recomputed on every invoice
		// change; the write that triggered it is already saved, so a failure
		// here is logged (the next refresh corrects it) instead of failing it.
		if _, err := r.pool.Exec(ctx, `UPDATE dms_outlets SET outstanding_ugx = $2 WHERE id = $1`, outletID, total); err != nil {
			slog.ErrorContext(ctx, "dms: outlet balance not refreshed", "outlet", outletID, "err", err)
		}
		return
	}
	r.mem.mu.Lock()
	defer r.mem.mu.Unlock()
	for i := range r.mem.outlets {
		if r.mem.outlets[i].ID == outletID {
			r.mem.outlets[i].OutstandingUGX = total
		}
	}
}

// findScheme looks a scheme up by id, then by name. Not finding it is
// (_, false, nil); a failed read is an error.
func (r *Repository) findScheme(ctx context.Context, ref string) (models.Scheme, bool, error) {
	if ref == "" {
		return models.Scheme{}, false, nil
	}
	s := r.secondary()
	sch, err := s.schemes.get(ctx, ref)
	if err == nil {
		return sch, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return models.Scheme{}, false, err
	}
	rows, _, err := s.schemes.list(ctx, DocFilter{Limit: 5000})
	if err != nil {
		return models.Scheme{}, false, err
	}
	for _, sch := range rows {
		if lower(sch.Name) == lower(ref) {
			return sch, true, nil
		}
	}
	return models.Scheme{}, false, nil
}

func schemeEligible(sch models.Scheme, o models.Outlet) bool {
	if sch.Segment != "" && lower(sch.Segment) != lower(o.Segment) {
		return false
	}
	if sch.VolumeTier != "" && lower(sch.VolumeTier) != lower(o.VolumeTier) {
		return false
	}
	return true
}

// SecondaryInvoiceInput is the create/update payload plus who is acting, so
// an override can be attributed even when the form left overrideBy blank.
type SecondaryInvoiceInput struct {
	models.SecondaryInvoice
	Actor string `json:"-"`
	// CanOverride is whether the caller holds the supervisor grant.
	CanOverride bool `json:"-"`
}

func normaliseSecondaryInvoice(in *models.SecondaryInvoice) error {
	if len(in.Lines) > 0 {
		var totalQty, totalAmt, totalScheme float64
		for i := range in.Lines {
			line := &in.Lines[i]
			line.ItemID = strings.TrimSpace(line.ItemID)
			if line.ItemID == "" {
				return invalid("each invoice line needs an item")
			}
			if line.Quantity <= 0 {
				return invalid("invoice line %s needs a quantity", line.ItemID)
			}
			line.Quantity = round2(line.Quantity)
			line.RewardQty = round2(line.RewardQty)
			line.SchemeValueUGX = round2(line.SchemeValueUGX)
			if line.UnitPriceUGX < 0 {
				return invalid("invoice line %s needs a non-negative unit price", line.ItemID)
			}
			if line.AmountUGX <= 0 {
				line.AmountUGX = round2(line.Quantity * line.UnitPriceUGX)
			} else {
				line.AmountUGX = round2(line.AmountUGX)
			}
			totalQty += line.Quantity
			totalAmt += line.AmountUGX
			totalScheme += line.SchemeValueUGX
		}
		in.Quantity = round2(totalQty)
		in.AmountUGX = round2(totalAmt)
		if totalScheme > 0 || in.SchemeValueUGX <= 0 {
			in.SchemeValueUGX = round2(totalScheme)
		}
		if in.ItemID == "" {
			in.ItemID = in.Lines[0].ItemID
		}
		if in.Batch == "" {
			in.Batch = in.Lines[0].Batch
		}
		if in.UnitPriceUGX <= 0 && in.Quantity > 0 {
			in.UnitPriceUGX = round2(in.AmountUGX / in.Quantity)
		}
		return nil
	}
	if in.Quantity > 0 && in.UnitPriceUGX > 0 {
		in.AmountUGX = round2(in.Quantity * in.UnitPriceUGX)
	}
	return nil
}

func (r *Repository) validateInvoice(ctx context.Context, in *SecondaryInvoiceInput, existing *models.SecondaryInvoice) error {
	in.SaleKind = "secondary"
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = "invoiced"
	}
	if in.OutletID == "" {
		return invalid("a secondary invoice needs an outlet")
	}
	outlet, err := r.GetOutlet(in.OutletID)
	if err != nil {
		return missingRef(err, "outlet %q not found", in.OutletID)
	}
	if err := normaliseSecondaryInvoice(&in.SecondaryInvoice); err != nil {
		return err
	}
	if err := r.applySalesTax(ctx, &in.SecondaryInvoice, existing); err != nil {
		return err
	}
	// Default the selling rep from the beat when the form left it blank.
	if strings.TrimSpace(in.RepID) == "" && strings.TrimSpace(in.BeatID) != "" {
		beat, err := r.GetBeat(in.BeatID)
		switch {
		case err == nil:
			in.RepID = beat.RepID
		case !errors.Is(err, ErrNotFound):
			return err
		}
	}
	if in.AmountUGX <= 0 {
		return invalid("a secondary invoice needs a quantity and price")
	}
	// History is never edited: a confirmed amount is corrected by a linked
	// return or collection, not by typing a new figure.
	if existing != nil && isConfirmedInvoice(existing.Status) && round2(existing.AmountUGX) != in.AmountUGX {
		return conflictf("invoice %s is confirmed; its amount is not edited — raise a return or a reversing collection", existing.ID)
	}
	// Sell only what is on that van (aggregate qty across lines).
	if in.VanLoadID != "" && in.Quantity > 0 {
		onVan, err := r.VanOnHand(in.VanLoadID)
		if err != nil {
			return missingRef(err, "van load %q not found", in.VanLoadID)
		}
		if existing != nil && existing.VanLoadID == in.VanLoadID && isConfirmedInvoice(existing.Status) {
			onVan += existing.Quantity
		}
		if in.Quantity > onVan+0.009 {
			return conflictf("only %.2f on van %s; cannot invoice %.2f", onVan, in.VanLoadID, in.Quantity)
		}
	}
	// Credit rules.
	terms := in.PaymentTerms
	if terms == "" {
		terms = outlet.PaymentTerms
	}
	if terms == "" {
		terms = "Cash on delivery"
	}
	in.PaymentTerms = terms
	if !isCashTerms(terms) && isConfirmedInvoice(in.Status) {
		if lower(outlet.KYCStatus) != "approved" {
			return conflictf("outlet %s is cash-only until KYC is approved", outlet.ID)
		}
		current, err := r.OutletOutstanding(outlet.ID)
		if err != nil {
			return err
		}
		if existing != nil && isConfirmedInvoice(existing.Status) {
			current -= existing.OutstandingUGX
		}
		over := round2(current + in.AmountUGX - outlet.CreditLimitUGX)
		if over > 0.009 {
			if !in.CreditOverride {
				return conflictf("credit limit %.2f would be exceeded by %.2f; a supervisor override with a reason is required", outlet.CreditLimitUGX, over)
			}
			if strings.TrimSpace(in.OverrideReason) == "" {
				return conflictf("a credit-limit override requires a reason")
			}
			if !in.CanOverride {
				return conflictf("a credit-limit override needs the supervisor grant")
			}
			if in.OverrideBy == "" {
				in.OverrideBy = in.Actor
			}
		}
	}
	// Scheme eligibility and budget.
	if in.SchemeID != "" {
		sch, ok, err := r.findScheme(ctx, in.SchemeID)
		if err != nil {
			return err
		}
		if !ok {
			return invalid("scheme %q not found", in.SchemeID)
		}
		in.SchemeID = sch.ID
		if !schemeEligible(sch, outlet) {
			return conflictf("outlet %s is not eligible for scheme %s", outlet.ID, sch.Name)
		}
		if lower(sch.Status) != "active" {
			return conflictf("scheme %s is %s", sch.Name, sch.Status)
		}
	}
	return nil
}

func (r *Repository) CreateSecondaryInvoice(in SecondaryInvoiceInput) (models.SecondaryInvoice, error) {
	ctx := r.bg()
	s := r.secondary()
	if err := r.validateInvoice(ctx, &in, nil); err != nil {
		return models.SecondaryInvoice{}, err
	}
	inv := in.SecondaryInvoice
	id, err := s.invoices.nextID(ctx, r, "SINV")
	if err != nil {
		return models.SecondaryInvoice{}, err
	}
	inv.ID = id
	inv.CreatedAt, inv.UpdatedAt = now(), now()
	inv.OutstandingUGX = 0
	if isConfirmedInvoice(inv.Status) {
		inv.OutstandingUGX = inv.AmountUGX
	}
	if err := s.invoices.insert(ctx, inv); err != nil {
		return inv, err
	}
	return r.refreshInvoice(ctx, inv.ID)
}

func (r *Repository) UpdateSecondaryInvoice(id string, in SecondaryInvoiceInput) (models.SecondaryInvoice, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.invoices.get(ctx, id)
	if err != nil {
		return cur, err
	}
	if err := r.validateInvoice(ctx, &in, &cur); err != nil {
		return cur, err
	}
	inv := in.SecondaryInvoice
	inv.ID, inv.CreatedAt, inv.UpdatedAt = cur.ID, cur.CreatedAt, now()
	if lower(inv.Status) == "void" {
		has, err := r.invoiceHasCollections(ctx, id)
		if err != nil {
			return cur, err
		}
		if has {
			return cur, conflictf("invoice %s has collections against it; void those first", id)
		}
	}
	if err := s.invoices.update(ctx, inv); err != nil {
		return cur, err
	}
	out, err := r.refreshInvoice(ctx, id)
	if cur.OutletID != inv.OutletID {
		r.refreshOutletBalance(ctx, cur.OutletID)
	}
	return out, err
}

func (r *Repository) invoiceHasCollections(ctx context.Context, id string) (bool, error) {
	cols, _, err := r.secondary().collects.list(ctx, DocFilter{RefID: id, Limit: 5000})
	if err != nil {
		return false, err
	}
	for _, c := range cols {
		if lower(c.Status) != "void" {
			return true, nil
		}
	}
	return false, nil
}

// openReturns lists the ids of an invoice's returns that are not cancelled.
func (r *Repository) openReturns(ctx context.Context, invoiceID string) ([]string, error) {
	rets, _, err := r.secondary().returns.list(ctx, DocFilter{RefID: invoiceID, Limit: 5000})
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, ret := range rets {
		if lower(ret.Status) != "cancelled" {
			ids = append(ids, ret.ID)
		}
	}
	return ids, nil
}

func (r *Repository) DeleteSecondaryInvoice(id string) error {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.invoices.get(ctx, id)
	if err != nil {
		return err
	}
	if isConfirmedInvoice(cur.Status) {
		return conflictf("invoice %s is confirmed; void it rather than deleting it", id)
	}
	// A return whose invoice is gone cannot be edited or credited any more.
	open, err := r.openReturns(ctx, id)
	if err != nil {
		return err
	}
	if len(open) > 0 {
		return conflictf("invoice %s has returns against it (%s); cancel those first", id, strings.Join(open, ", "))
	}
	if err := s.invoices.delete(ctx, id); err != nil {
		return err
	}
	r.refreshOutletBalance(ctx, cur.OutletID)
	return nil
}

/* ─────────────────────────── collections ───────────────────────────── */

func (r *Repository) ListCollections(f DocFilter) ([]models.Collection, int, error) {
	return r.secondary().collects.list(r.bg(), f)
}

func (r *Repository) validateCollection(ctx context.Context, in *models.Collection, existing *models.Collection) (models.SecondaryInvoice, error) {
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = "collected"
	}
	in.Method = lower(strings.ReplaceAll(in.Method, " ", "_"))
	if in.Method == "" {
		in.Method = "cash"
	}
	if in.InvoiceID == "" {
		return models.SecondaryInvoice{}, invalid("a collection is against a specific invoice")
	}
	inv, err := r.secondary().invoices.get(ctx, in.InvoiceID)
	if err != nil {
		return inv, missingRef(err, "invoice %q not found", in.InvoiceID)
	}
	if !isConfirmedInvoice(inv.Status) {
		return inv, conflictf("invoice %s is %s; only a confirmed invoice takes a payment", inv.ID, inv.Status)
	}
	in.OutletID = inv.OutletID
	if in.AmountUGX <= 0 {
		return inv, invalid("a collection needs an amount")
	}
	if in.Status != "void" {
		remaining := inv.OutstandingUGX
		if existing != nil && lower(existing.Status) != "void" && existing.InvoiceID == inv.ID {
			remaining += existing.AmountUGX
		}
		if in.AmountUGX > remaining+0.009 {
			return inv, conflictf("invoice %s has %.2f outstanding; cannot collect %.2f", inv.ID, remaining, in.AmountUGX)
		}
		in.RemainingOnInvoiceUGX = round2(remaining - in.AmountUGX)
	}
	return inv, nil
}

func (r *Repository) CreateCollection(in models.Collection) (models.Collection, error) {
	ctx := r.bg()
	s := r.secondary()
	if _, err := r.validateCollection(ctx, &in, nil); err != nil {
		return models.Collection{}, err
	}
	id, err := s.collects.nextID(ctx, r, "COL")
	if err != nil {
		return models.Collection{}, err
	}
	in.ID = id
	in.CreatedAt, in.UpdatedAt = now(), now()
	if err := s.collects.insert(ctx, in); err != nil {
		return in, err
	}
	_, err = r.refreshInvoice(ctx, in.InvoiceID)
	return in, err
}

func (r *Repository) UpdateCollection(id string, in models.Collection) (models.Collection, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.collects.get(ctx, id)
	if err != nil {
		return cur, err
	}
	// A recorded payment's amount is history — void and re-collect.
	if lower(cur.Status) != "void" && in.AmountUGX > 0 && round2(in.AmountUGX) != round2(cur.AmountUGX) {
		return cur, conflictf("collection %s is recorded; void it and collect again rather than editing the amount", id)
	}
	if in.AmountUGX <= 0 {
		in.AmountUGX = cur.AmountUGX
	}
	if in.InvoiceID == "" {
		in.InvoiceID = cur.InvoiceID
	}
	if _, err := r.validateCollection(ctx, &in, &cur); err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	if err := s.collects.update(ctx, in); err != nil {
		return cur, err
	}
	if _, err := r.refreshInvoice(ctx, in.InvoiceID); err != nil {
		return in, err
	}
	if cur.InvoiceID != in.InvoiceID {
		r.refreshInvoiceLogged(ctx, cur.InvoiceID)
	}
	return in, nil
}

func (r *Repository) DeleteCollection(id string) error {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.collects.get(ctx, id)
	if err != nil {
		return err
	}
	if lower(cur.Status) != "void" {
		return conflictf("collection %s is recorded; void it rather than deleting it", id)
	}
	if err := s.collects.delete(ctx, id); err != nil {
		return err
	}
	r.refreshInvoiceLogged(ctx, cur.InvoiceID)
	return nil
}

/* ───────────────────────── outlet returns ──────────────────────────── */

var returnReasons = map[string]string{
	"unsold-slow-mover":  "stock_receipt",
	"expired":            "write_off",
	"damaged-in-transit": "write_off",
	"quality-complaint":  "write_off",
	"other":              "stock_receipt",
}

// ReturnReasons is the vocabulary, for the catalogue and the client.
func ReturnReasons() []string {
	return []string{"unsold-slow-mover", "expired", "damaged-in-transit", "quality-complaint", "other"}
}

func (r *Repository) ListOutletReturns(f DocFilter) ([]models.OutletReturn, int, error) {
	return r.secondary().returns.list(r.bg(), f)
}

// invoicedQuantity is how many units of itemID the invoice delivered, free
// scheme units included. matched is false, with the whole invoice's units,
// when itemID is empty or not named on the invoice.
func invoicedQuantity(inv models.SecondaryInvoice, itemID string) (qty float64, matched bool) {
	want := lower(itemID)
	if len(inv.Lines) == 0 {
		return inv.Quantity, want != "" && lower(inv.ItemID) == want
	}
	var total, item float64
	for _, line := range inv.Lines {
		units := line.Quantity + line.RewardQty
		total += units
		if want != "" && lower(line.ItemID) == want {
			item += units
			matched = true
		}
	}
	if matched {
		return round2(item), true
	}
	return round2(total), false
}

// invoicedItems lists the products an invoice names, each once.
func invoicedItems(inv models.SecondaryInvoice) []string {
	names := []string{inv.ItemID}
	if len(inv.Lines) > 0 {
		names = names[:0]
		for _, line := range inv.Lines {
			names = append(names, line.ItemID)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" && !seen[lower(name)] {
			seen[lower(name)] = true
			out = append(out, name)
		}
	}
	return out
}

// invoicedValue is what the invoice charged for itemID, and for how many paid
// units. For an item the invoice does not name it is the whole invoice.
func invoicedValue(inv models.SecondaryInvoice, itemID string) (amount, units float64) {
	want := lower(itemID)
	matched := false
	for _, line := range inv.Lines {
		if want == "" || lower(line.ItemID) != want {
			continue
		}
		matched = true
		units += line.Quantity
		if line.TotalUGX > 0 {
			amount += line.TotalUGX // tax included: what the shop was charged
		} else if line.AmountUGX > 0 {
			amount += line.AmountUGX
		} else {
			amount += line.Quantity * line.UnitPriceUGX
		}
	}
	if matched {
		return round2(amount), units
	}
	return inv.AmountUGX, inv.Quantity
}

// checkReturnLimit refuses a return of a product the invoice does not name,
// and one that, with the invoice's other returns,
// takes back more units than the invoice sold or credits more than its value.
// A return with no credit amount is credited here at its own product's price,
// up to what that product, and the invoice, still have to credit: free scheme
// units carry no value of their own.
// Cancelled returns do not count, and cancelling one is always allowed.
// selfID is the return being edited, "" for a new one.
func (r *Repository) checkReturnLimit(ctx context.Context, in *models.OutletReturn, inv models.SecondaryInvoice, selfID string) error {
	if in.Status == "cancelled" {
		return nil
	}
	others, _, err := r.secondary().returns.list(ctx, DocFilter{RefID: inv.ID, Limit: 5000})
	if err != nil {
		return err
	}
	sold, matched := invoicedQuantity(inv, in.ItemID)
	allUnits, _ := invoicedQuantity(inv, "")
	var itemReturned, allReturned, credited, itemCredited float64
	var storedItem string
	for _, o := range others {
		if selfID != "" && o.ID == selfID {
			storedItem = o.ItemID
		}
		if o.ID == selfID || o.InvoiceID != inv.ID || lower(o.Status) == "cancelled" {
			continue
		}
		allReturned += o.Quantity
		credited += o.CreditAmountUGX
		if lower(o.ItemID) == lower(in.ItemID) {
			itemReturned += o.Quantity
			itemCredited += o.CreditAmountUGX
		}
	}
	// A return stored before this rule keeps its product, so it can still be
	// credited; naming a different one is checked.
	if named := invoicedItems(inv); !matched && lower(in.ItemID) != "" && len(named) > 0 && lower(in.ItemID) != lower(storedItem) {
		return conflictf("%s is not on invoice %s, which has %s", strings.TrimSpace(in.ItemID), inv.ID, strings.Join(named, ", "))
	}
	left := round2(allUnits - allReturned)
	if matched {
		left = math.Min(left, round2(sold-itemReturned))
	}
	left = math.Max(0, left)
	if in.Quantity > left+0.009 {
		return conflictf("only %.2f left to return on invoice %s; cannot return %.2f", left, inv.ID, in.Quantity)
	}
	creditLeft := math.Max(0, round2(inv.AmountUGX-credited))
	if value, units := invoicedValue(inv, in.ItemID); in.CreditAmountUGX <= 0 && units > 0 {
		credit := math.Min(value/units*in.Quantity, creditLeft)
		if matched {
			credit = math.Min(credit, value-itemCredited)
		}
		in.CreditAmountUGX = math.Max(0, round2(credit))
	}
	if in.CreditAmountUGX > creditLeft+0.009 {
		return conflictf("invoice %s has %.2f left to credit; cannot credit %.2f", inv.ID, creditLeft, in.CreditAmountUGX)
	}
	return nil
}

func (r *Repository) validateReturn(ctx context.Context, in *models.OutletReturn, selfID string) error {
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = "received"
	}
	in.Reason = lower(strings.ReplaceAll(in.Reason, " ", "-"))
	disposition, ok := returnReasons[in.Reason]
	if !ok {
		return invalid("reason must be one of %s", strings.Join(ReturnReasons(), ", "))
	}
	in.InventoryDisposition = disposition
	if in.Quantity <= 0 {
		return invalid("a return needs a quantity")
	}
	if in.InvoiceID != "" {
		inv, err := r.secondary().invoices.get(ctx, in.InvoiceID)
		// Cancelling a saved return works even when its invoice is gone.
		orphan := errors.Is(err, ErrNotFound) && selfID != "" && in.Status == "cancelled"
		if err != nil && !orphan {
			return missingRef(err, "invoice %q not found", in.InvoiceID)
		}
		if !orphan {
			if in.OutletID == "" {
				in.OutletID = inv.OutletID
			}
			if in.VanLoadID == "" {
				in.VanLoadID = inv.VanLoadID
			}
			if err := r.checkReturnLimit(ctx, in, inv, selfID); err != nil {
				return err
			}
		}
	}
	if in.OutletID == "" {
		return invalid("a return needs an outlet")
	}
	if _, err := r.GetOutlet(in.OutletID); err != nil {
		return missingRef(err, "outlet %q not found", in.OutletID)
	}
	return nil
}

func (r *Repository) CreateOutletReturn(in models.OutletReturn) (models.OutletReturn, error) {
	ctx := r.bg()
	s := r.secondary()
	if err := r.validateReturn(ctx, &in, ""); err != nil {
		return models.OutletReturn{}, err
	}
	id, err := s.returns.nextID(ctx, r, "RET")
	if err != nil {
		return models.OutletReturn{}, err
	}
	in.ID = id
	in.CreatedAt, in.UpdatedAt = now(), now()
	if err := s.returns.insert(ctx, in); err != nil {
		return in, err
	}
	if in.InvoiceID != "" {
		r.refreshInvoiceLogged(ctx, in.InvoiceID)
	}
	return in, nil
}

func (r *Repository) UpdateOutletReturn(id string, in models.OutletReturn) (models.OutletReturn, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.returns.get(ctx, id)
	if err != nil {
		return cur, err
	}
	if lower(cur.Status) == "credited" && lower(in.Status) != "cancelled" &&
		(round2(in.Quantity) != round2(cur.Quantity) || (in.CreditAmountUGX > 0 && round2(in.CreditAmountUGX) != round2(cur.CreditAmountUGX))) {
		return cur, conflictf("return %s is credited; cancel it and raise a new one rather than editing it", id)
	}
	if err := r.validateReturn(ctx, &in, id); err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	if err := s.returns.update(ctx, in); err != nil {
		return cur, err
	}
	for _, ref := range []string{in.InvoiceID, cur.InvoiceID} {
		if ref != "" {
			r.refreshInvoiceLogged(ctx, ref)
		}
	}
	return in, nil
}

func (r *Repository) DeleteOutletReturn(id string) error {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.returns.get(ctx, id)
	if err != nil {
		return err
	}
	if lower(cur.Status) == "credited" {
		return conflictf("return %s is credited; cancel it rather than deleting it", id)
	}
	if err := s.returns.delete(ctx, id); err != nil {
		return err
	}
	if cur.InvoiceID != "" {
		r.refreshInvoiceLogged(ctx, cur.InvoiceID)
	}
	return nil
}

/* ─────────────────────── van reconciliations ───────────────────────── */

func (r *Repository) ListVanRecons(f DocFilter) ([]models.VanRecon, int, error) {
	return r.secondary().recons.list(r.bg(), f)
}

// closeVanRecon computes the stock and cash close against the PRD identity
//
//	loaded = sold + returned + remaining
//
// where sold is net of outlet returns (goods back on the van) and returned is
// what the rep handed back to the warehouse. When the recon names a van load,
// loaded and sold come from the service's own records — the form's figures
// are not trusted over the ledger; returned and remaining are the count at
// the close. Confirming with an unexplained exception is refused.
func (r *Repository) closeVanRecon(ctx context.Context, in *models.VanRecon) error {
	in.Status = lower(in.Status)
	if in.VanLoadID != "" {
		load, err := r.secondary().vanLoads.get(ctx, in.VanLoadID)
		if err != nil {
			return missingRef(err, "van load %q not found", in.VanLoadID)
		}
		in.LoadedQty = load.Quantity
		sold, err := r.vanSold(ctx, in.VanLoadID)
		if err != nil {
			return err
		}
		back, err := r.vanReturned(ctx, in.VanLoadID)
		if err != nil {
			return err
		}
		in.SoldQty = round2(sold - back)
		if in.VanID == "" {
			in.VanID = load.VehicleID
		}
	}
	in.StockVariance = round2(in.LoadedQty - in.SoldQty - in.ReturnedQty - in.RemainingQty)
	in.CashVariance = round2(in.CollectedCashUGX - in.DepositedCashUGX)
	stockOK := math.Abs(in.StockVariance) < 0.005
	cashOK := math.Abs(in.CashVariance) < 0.005
	in.StockException = map[bool]string{true: "balanced", false: "exception"}[stockOK]
	in.CashException = map[bool]string{true: "balanced", false: "exception"}[cashOK]

	wantConfirm := in.Status == "confirmed"
	if !stockOK && strings.TrimSpace(in.StockExplanation) == "" && wantConfirm {
		return conflictf("stock does not balance (variance %.2f) and no explanation was given", in.StockVariance)
	}
	if !cashOK && strings.TrimSpace(in.CashExplanation) == "" && wantConfirm {
		return conflictf("cash does not balance (variance %.2f) and no explanation was given", in.CashVariance)
	}
	switch {
	case wantConfirm:
		in.Status = "confirmed"
	case in.Status == "open" || in.Status == "":
		if stockOK && cashOK {
			in.Status = "balanced"
		} else {
			in.Status = "exception"
		}
	default:
		if stockOK && cashOK {
			in.Status = "balanced"
		} else {
			in.Status = "exception"
		}
	}
	return nil
}

func (r *Repository) CreateVanRecon(in models.VanRecon) (models.VanRecon, error) {
	ctx := r.bg()
	s := r.secondary()
	if in.VanLoadID == "" {
		return models.VanRecon{}, invalid("a van close needs a van load")
	}
	if err := r.closeVanRecon(ctx, &in); err != nil {
		return models.VanRecon{}, err
	}
	id, err := s.recons.nextID(ctx, r, "VRC")
	if err != nil {
		return models.VanRecon{}, err
	}
	in.ID = id
	in.CreatedAt, in.UpdatedAt = now(), now()
	return in, s.recons.insert(ctx, in)
}

func (r *Repository) UpdateVanRecon(id string, in models.VanRecon) (models.VanRecon, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.recons.get(ctx, id)
	if err != nil {
		return cur, err
	}
	if lower(cur.Status) == "confirmed" {
		return cur, conflictf("van close %s is confirmed", id)
	}
	if in.VanLoadID == "" {
		in.VanLoadID = cur.VanLoadID
	}
	if err := r.closeVanRecon(ctx, &in); err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	return in, s.recons.update(ctx, in)
}

func (r *Repository) DeleteVanRecon(id string) error {
	ctx := r.bg()
	cur, err := r.secondary().recons.get(ctx, id)
	if err != nil {
		return err
	}
	if lower(cur.Status) == "confirmed" {
		return conflictf("van close %s is confirmed", id)
	}
	return r.secondary().recons.delete(ctx, id)
}

/* ──────────────────────────── schemes ──────────────────────────────── */

func (r *Repository) ListSchemes(f DocFilter) ([]models.Scheme, int, error) {
	return r.secondary().schemes.list(r.bg(), f)
}

// refreshScheme recomputes redemption from confirmed invoices and flips the
// scheme to exhausted the moment the budget or volume is used up.
func (r *Repository) refreshScheme(ctx context.Context, id string) {
	s := r.secondary()
	sch, err := s.schemes.get(ctx, id)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			slog.ErrorContext(ctx, "dms: scheme redemption not refreshed", "scheme", id, "err", err)
		}
		return
	}
	rows, _, err := s.invoices.list(ctx, DocFilter{Limit: 5000})
	if err != nil {
		slog.ErrorContext(ctx, "dms: scheme redemption not refreshed", "scheme", id, "err", err)
		return
	}
	var value, volume float64
	for _, inv := range rows {
		if inv.SchemeID == id && isConfirmedInvoice(inv.Status) {
			value += inv.SchemeValueUGX
			volume += inv.Quantity
		}
	}
	sch.RedeemedValueUGX, sch.RedeemedVolume = round2(value), round2(volume)
	exhausted := (sch.AllocatedBudgetUGX > 0 && sch.RedeemedValueUGX >= sch.AllocatedBudgetUGX) ||
		(sch.AllocatedVolume > 0 && sch.RedeemedVolume >= sch.AllocatedVolume)
	switch {
	case exhausted && lower(sch.Status) == "active":
		sch.Status = "exhausted"
	case !exhausted && lower(sch.Status) == "exhausted":
		sch.Status = "active"
	}
	sch.UpdatedAt = now()
	if err := s.schemes.update(ctx, sch); err != nil {
		slog.ErrorContext(ctx, "dms: scheme redemption not refreshed", "scheme", id, "err", err)
	}
}

func (r *Repository) CreateScheme(in models.Scheme) (models.Scheme, error) {
	ctx := r.bg()
	s := r.secondary()
	if strings.TrimSpace(in.Name) == "" {
		return models.Scheme{}, invalid("a scheme needs a name")
	}
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = "active"
	}
	id, err := s.schemes.nextID(ctx, r, "SCH")
	if err != nil {
		return models.Scheme{}, err
	}
	in.ID = id
	in.RedeemedValueUGX, in.RedeemedVolume = 0, 0
	in.CreatedAt, in.UpdatedAt = now(), now()
	return in, s.schemes.insert(ctx, in)
}

func (r *Repository) UpdateScheme(id string, in models.Scheme) (models.Scheme, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.schemes.get(ctx, id)
	if err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = cur.Status
	}
	if err := s.schemes.update(ctx, in); err != nil {
		return cur, err
	}
	r.refreshScheme(ctx, id)
	return s.schemes.get(ctx, id)
}

func (r *Repository) DeleteScheme(id string) error {
	ctx := r.bg()
	s := r.secondary()
	rows, _, err := s.invoices.list(ctx, DocFilter{Limit: 5000})
	if err != nil {
		return err
	}
	for _, inv := range rows {
		if inv.SchemeID == id && isConfirmedInvoice(inv.Status) {
			return conflictf("scheme %s has been redeemed on invoice %s; set it inactive instead", id, inv.ID)
		}
	}
	return s.schemes.delete(ctx, id)
}

/* ────────────────────────── rep targets ────────────────────────────── */

func pct(actual, target float64) float64 {
	if target <= 0 {
		return 0
	}
	return round2(actual / target * 100)
}

// computeTarget: achievement is the mean of the three attainment percentages
// and incentive is rate × achievement — never typed as the source of truth.
func computeTarget(in *models.RepTarget) error {
	if strings.TrimSpace(in.RepID) == "" && strings.TrimSpace(in.RepName) == "" {
		return invalid("a target needs a rep")
	}
	if strings.TrimSpace(in.Period) == "" {
		return invalid("a target needs a period")
	}
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = "active"
	}
	var skuTarget float64
	for i := range in.SkuLines {
		line := &in.SkuLines[i]
		line.ItemID = strings.TrimSpace(line.ItemID)
		line.VolumeTarget = round2(line.VolumeTarget)
		line.VolumeActual = round2(line.VolumeActual)
		skuTarget += line.VolumeTarget
	}
	if in.VolumeTarget <= 0 && skuTarget > 0 {
		in.VolumeTarget = round2(skuTarget)
	}
	in.VolumePct = pct(in.VolumeActual, in.VolumeTarget)
	in.CollectionPct = pct(in.CollectionActual, in.CollectionTarget)
	in.OnboardingPct = pct(in.OnboardedActual, in.OnboardingTarget)
	var sum, n float64
	for _, p := range []struct{ target, pct float64 }{
		{in.VolumeTarget, in.VolumePct}, {in.CollectionTarget, in.CollectionPct}, {in.OnboardingTarget, in.OnboardingPct},
	} {
		if p.target > 0 {
			sum += p.pct
			n++
		}
	}
	if n > 0 {
		in.AchievementPct = round2(sum / n)
	} else {
		in.AchievementPct = 0
	}
	in.IncentiveUGX = round2(in.IncentiveRate * in.AchievementPct / 100)
	return nil
}

func autoActualsEnabled(in *models.RepTarget) bool {
	return in.AutoActuals == nil || *in.AutoActuals
}

// refreshRepTargetActuals rolls volume/collection/onboarding (and per-SKU
// actuals) from secondary invoices and collections for the target period.
//
// A failed read is returned: actuals of zero would read as a rep who sold
// nothing. An unknown rep is not an error — the target then counts every beat.
func (r *Repository) refreshRepTargetActuals(ctx context.Context, in *models.RepTarget) error {
	if !autoActualsEnabled(in) {
		return nil
	}
	period := strings.TrimSpace(in.Period)
	if period == "" {
		return nil
	}
	beatID := ""
	rep, err := r.GetRep(in.RepID)
	switch {
	case err == nil:
		beatID = rep.BeatID
		if in.RepName == "" {
			in.RepName = rep.Name
		}
	case !errors.Is(err, ErrNotFound):
		return err
	}
	invoices, _, err := r.secondary().invoices.list(ctx, DocFilter{Limit: 5000})
	if err != nil {
		return err
	}
	collections, _, err := r.secondary().collects.list(ctx, DocFilter{Limit: 5000})
	if err != nil {
		return err
	}

	firstSale := map[string]string{} // outlet → earliest confirmed invoice date
	skuQty := map[string]float64{}
	var volume, collected float64
	invoiceInPeriod := map[string]bool{}

	for _, inv := range invoices {
		if !isConfirmedInvoice(inv.Status) {
			continue
		}
		if !strings.HasPrefix(inv.Date, period) {
			continue
		}
		if beatID != "" && inv.BeatID != "" && inv.BeatID != beatID {
			continue
		}
		if beatID != "" && inv.BeatID == "" {
			out, err := r.GetOutlet(inv.OutletID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if err == nil && out.BeatID != beatID {
				continue
			}
		}
		volume += inv.Quantity
		skuQty[inv.ItemID] += inv.Quantity
		invoiceInPeriod[inv.ID] = true
		if prev, ok := firstSale[inv.OutletID]; !ok || inv.Date < prev {
			firstSale[inv.OutletID] = inv.Date
		}
	}
	for _, col := range collections {
		if lower(col.Status) == "void" {
			continue
		}
		if !strings.HasPrefix(col.Date, period) {
			continue
		}
		if !invoiceInPeriod[col.InvoiceID] {
			continue
		}
		collected += col.AmountUGX
	}

	// Onboarded = outlets whose first confirmed sale in this beat falls in period.
	onboarded := 0.0
	earliest := map[string]string{}
	for _, inv := range invoices {
		if !isConfirmedInvoice(inv.Status) {
			continue
		}
		if beatID != "" && inv.BeatID != "" && inv.BeatID != beatID {
			continue
		}
		if prev, ok := earliest[inv.OutletID]; !ok || inv.Date < prev {
			earliest[inv.OutletID] = inv.Date
		}
	}
	for outletID, first := range earliest {
		if strings.HasPrefix(first, period) {
			if _, ok := firstSale[outletID]; ok {
				onboarded++
			}
		}
	}

	in.VolumeActual = round2(volume)
	in.CollectionActual = round2(collected)
	in.OnboardedActual = onboarded
	for i := range in.SkuLines {
		in.SkuLines[i].VolumeActual = round2(skuQty[in.SkuLines[i].ItemID])
	}
	return nil
}

func (r *Repository) CreateRepTarget(in models.RepTarget) (models.RepTarget, error) {
	ctx := r.bg()
	s := r.secondary()
	if err := r.refreshRepTargetActuals(ctx, &in); err != nil {
		return models.RepTarget{}, err
	}
	if err := computeTarget(&in); err != nil {
		return models.RepTarget{}, err
	}
	id, err := s.targets.nextID(ctx, r, "TGT")
	if err != nil {
		return models.RepTarget{}, err
	}
	in.ID = id
	in.CreatedAt, in.UpdatedAt = now(), now()
	return in, s.targets.insert(ctx, in)
}

func (r *Repository) UpdateRepTarget(id string, in models.RepTarget) (models.RepTarget, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.targets.get(ctx, id)
	if err != nil {
		return cur, err
	}
	if lower(cur.Status) == "closed" && lower(in.Status) != "active" {
		return cur, conflictf("target %s is closed", id)
	}
	if err := r.refreshRepTargetActuals(ctx, &in); err != nil {
		return cur, err
	}
	if err := computeTarget(&in); err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	return in, s.targets.update(ctx, in)
}

func (r *Repository) ListRepTargets(f DocFilter) ([]models.RepTarget, int, error) {
	ctx := r.bg()
	items, total, err := r.secondary().targets.list(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	for i := range items {
		if err := r.refreshRepTargetActuals(ctx, &items[i]); err != nil {
			return nil, 0, err
		}
		_ = computeTarget(&items[i])
	}
	return items, total, nil
}

func (r *Repository) GetRepTarget(id string) (models.RepTarget, error) {
	ctx := r.bg()
	item, err := r.secondary().targets.get(ctx, id)
	if err != nil {
		return item, err
	}
	if err := r.refreshRepTargetActuals(ctx, &item); err != nil {
		return item, err
	}
	_ = computeTarget(&item)
	return item, nil
}

func (r *Repository) DeleteRepTarget(id string) error {
	return r.secondary().targets.delete(r.bg(), id)
}

/* ───────────────────────── damage claims ───────────────────────────── */

func (r *Repository) ListDamageClaims(f DocFilter) ([]models.DamageClaim, int, error) {
	return r.secondary().claims.list(r.bg(), f)
}

func (r *Repository) validateClaim(ctx context.Context, in *models.DamageClaim) error {
	in.Status = lower(strings.ReplaceAll(in.Status, " ", "_"))
	if in.Status == "" {
		in.Status = "open"
	}
	if in.OutletReturnID != "" {
		ret, err := r.secondary().returns.get(ctx, in.OutletReturnID)
		if err != nil {
			return missingRef(err, "outlet return %q not found", in.OutletReturnID)
		}
		if in.ItemID == "" {
			in.ItemID = ret.ItemID
		}
		if in.Quantity <= 0 {
			in.Quantity = ret.Quantity
		}
	}
	if in.Quantity <= 0 && in.OutletReturnID == "" {
		return invalid("a damage claim needs a quantity or an outlet return")
	}
	return nil
}

func (r *Repository) CreateDamageClaim(in models.DamageClaim) (models.DamageClaim, error) {
	ctx := r.bg()
	s := r.secondary()
	if err := r.validateClaim(ctx, &in); err != nil {
		return models.DamageClaim{}, err
	}
	id, err := s.claims.nextID(ctx, r, "DCL")
	if err != nil {
		return models.DamageClaim{}, err
	}
	in.ID = id
	in.CreatedAt, in.UpdatedAt = now(), now()
	return in, s.claims.insert(ctx, in)
}

func (r *Repository) UpdateDamageClaim(id string, in models.DamageClaim) (models.DamageClaim, error) {
	ctx := r.bg()
	s := r.secondary()
	cur, err := s.claims.get(ctx, id)
	if err != nil {
		return cur, err
	}
	if err := r.validateClaim(ctx, &in); err != nil {
		return cur, err
	}
	in.ID, in.CreatedAt, in.UpdatedAt = cur.ID, cur.CreatedAt, now()
	return in, s.claims.update(ctx, in)
}

func (r *Repository) DeleteDamageClaim(id string) error {
	return r.secondary().claims.delete(r.bg(), id)
}
