package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/iag/dms/backend/internal/models"
)

// What Finance has been told about an invoice.
const (
	FinanceSent    = "sent"
	FinanceWaiting = "waiting"  // it should go, but something has to be set first
	FinanceNotSent = "not_sent" // it is not IAG's own sale, or predates the start
)

// FinanceSender hands a sale's state to the event outbox. An error means it was
// not stored for sending.
type FinanceSender func(ctx context.Context, sale models.FinanceSaleState) error

// financeCustomer decides whether an outlet's sales are IAG's own, and which
// Finance customer they are booked to. An outlet linked to a Finance customer
// is one IAG invoices itself; otherwise its distributor decides, and one that
// does not say follows the default setting.
func (r *Repository) financeCustomer(set models.SalesSettings, outletID string) (code, status, reason string, err error) {
	outlet, err := r.GetOutlet(outletID)
	if err != nil {
		return "", "", "", err
	}
	if outlet.FinanceCustomerCode != "" {
		return outlet.FinanceCustomerCode, FinanceSent, "", nil
	}
	d, err := r.GetDistributor(outlet.DistributorID)
	if err != nil {
		return "", "", "", missingRef(err, "distributor %q not found", outlet.DistributorID)
	}
	owner := d.SalesOwner
	if owner == "" {
		owner = set.DefaultSalesOwner
	}
	switch owner {
	case models.SalesIndependent:
		return "", FinanceNotSent, d.Name + " sells for itself, so this is not IAG's income", nil
	case models.SalesOwn:
		if d.FinanceCustomerCode == "" {
			return "", FinanceWaiting, "choose the Finance customer for " + d.Name + ", or for this outlet", nil
		}
		return d.FinanceCustomerCode, FinanceSent, "", nil
	}
	return "", FinanceWaiting, "say in Sales settings whether " + d.Name + " sells for IAG or for itself", nil
}

// financeSaleState is the sale as Finance should hold it.
func financeSaleState(set models.SalesSettings, inv models.SecondaryInvoice, customer string, cols []models.Collection, rets []models.OutletReturn) models.FinanceSaleState {
	s := models.FinanceSaleState{
		ID: inv.ID, CustomerCode: customer, Description: "Shop sale " + inv.ID,
		Date: dateOnly(inv.Date), DueDate: dateOnly(inv.DueDate), Currency: "UGX",
		Void: lower(inv.Status) == "void", Total: round2(inv.AmountUGX), Tax: 0,
		Lines: []models.FinanceSaleLine{}, Payments: []models.FinanceSalePayment{}, Credits: []models.FinanceSaleCredit{},
	}
	if inv.TaxedByFinance {
		s.Tax = round2(inv.TaxUGX)
		for _, l := range inv.Lines {
			s.Lines = append(s.Lines, models.FinanceSaleLine{ItemCode: l.ItemID, TaxCode: l.TaxCode, Net: l.NetUGX, Tax: l.TaxUGX})
		}
	} else if len(inv.Lines) > 0 {
		for _, l := range inv.Lines {
			s.Lines = append(s.Lines, models.FinanceSaleLine{ItemCode: l.ItemID, Net: round2(l.AmountUGX)})
		}
	} else {
		s.Lines = append(s.Lines, models.FinanceSaleLine{ItemCode: inv.ItemID, Net: s.Total})
	}
	for _, c := range cols {
		if c.InvoiceID != inv.ID || lower(c.Status) == "void" {
			continue
		}
		s.Payments = append(s.Payments, models.FinanceSalePayment{
			ID: c.ID, Date: dateOnly(c.Date), Amount: round2(c.AmountUGX), Method: c.Method,
			CashAccount: set.PaymentAccounts[lower(c.Method)],
		})
	}
	for _, ret := range rets {
		if ret.InvoiceID != inv.ID || lower(ret.Status) != "credited" || ret.CreditAmountUGX <= 0 {
			continue
		}
		credit := models.FinanceSaleCredit{ID: ret.ID, Date: dateOnly(ret.Date), ItemCode: ret.ItemID, Amount: round2(ret.CreditAmountUGX), Reason: ret.Reason}
		if inv.TaxedByFinance {
			credit.Tax = returnTax(inv, ret)
		}
		s.Credits = append(s.Credits, credit)
	}
	sort.Slice(s.Payments, func(i, j int) bool { return s.Payments[i].ID < s.Payments[j].ID })
	sort.Slice(s.Credits, func(i, j int) bool { return s.Credits[i].ID < s.Credits[j].ID })
	return s
}

// returnTax is the tax inside a return's credit, in the proportion the
// returned product was taxed (the whole invoice's, when it names none).
func returnTax(inv models.SecondaryInvoice, ret models.OutletReturn) float64 {
	var tax, total float64
	for _, l := range inv.Lines {
		if lower(ret.ItemID) != "" && lower(l.ItemID) == lower(ret.ItemID) {
			tax, total = tax+l.TaxUGX, total+l.TotalUGX
		}
	}
	if total <= 0 {
		tax, total = inv.TaxUGX, inv.AmountUGX
	}
	if total <= 0 {
		return 0
	}
	return round2(math.Min(ret.CreditAmountUGX, ret.CreditAmountUGX*tax/total))
}

// unplacedPayment is the method of a payment nobody has chosen an account for.
func unplacedPayment(s models.FinanceSaleState) string {
	for _, p := range s.Payments {
		if p.CashAccount == "" {
			return p.Method
		}
	}
	return ""
}

func dateOnly(v string) string {
	if len(v) >= 10 {
		return v[:10]
	}
	return v
}

func saleDigest(s models.FinanceSaleState) string {
	s.Revision = 0
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SyncFinanceSale brings Finance up to date with one invoice.
func (r *Repository) SyncFinanceSale(ctx context.Context, invoiceID string, send FinanceSender) error {
	if invoiceID == "" {
		return nil
	}
	set, err := r.SalesSettings(ctx)
	if err != nil || !set.SendToFinance {
		return err
	}
	s := r.secondary()
	inv, err := s.invoices.get(ctx, invoiceID)
	if err != nil {
		return err
	}
	cols, _, err := s.collects.list(ctx, DocFilter{RefID: invoiceID, Limit: 5000})
	if err != nil {
		return err
	}
	rets, _, err := s.returns.list(ctx, DocFilter{RefID: invoiceID, Limit: 5000})
	if err != nil {
		return err
	}
	sales, err := r.FinanceSales(ctx)
	if err != nil {
		return err
	}
	_, err = r.syncSale(ctx, set, inv, cols, rets, sales[inv.ID], send)
	return err
}

// SyncFinanceSales goes over every invoice, so one whose message was not
// stored, or that was waiting for a setting, is sent. It returns how many went.
func (r *Repository) SyncFinanceSales(ctx context.Context, send FinanceSender) (int, error) {
	set, err := r.SalesSettings(ctx)
	if err != nil || !set.SendToFinance {
		return 0, err
	}
	s := r.secondary()
	invs, err := allDocs(ctx, s.invoices)
	if err != nil {
		return 0, err
	}
	allCols, err := allDocs(ctx, s.collects)
	if err != nil {
		return 0, err
	}
	allRets, err := allDocs(ctx, s.returns)
	if err != nil {
		return 0, err
	}
	sales, err := r.FinanceSales(ctx)
	if err != nil {
		return 0, err
	}
	cols, rets := map[string][]models.Collection{}, map[string][]models.OutletReturn{}
	for _, c := range allCols {
		cols[c.InvoiceID] = append(cols[c.InvoiceID], c)
	}
	for _, ret := range allRets {
		rets[ret.InvoiceID] = append(rets[ret.InvoiceID], ret)
	}
	sent := 0
	var firstErr error
	for _, inv := range invs {
		ok, err := r.syncSale(ctx, set, inv, cols[inv.ID], rets[inv.ID], sales[inv.ID], send)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if ok {
			sent++
		}
	}
	return sent, firstErr
}

func allDocs[T doc](ctx context.Context, t *docTable[T]) ([]T, error) {
	const page = 1000
	var out []T
	for offset := 0; ; offset += page {
		rows, total, err := t.list(ctx, DocFilter{Limit: page, Offset: offset})
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) == 0 || len(out) >= total {
			return out, nil
		}
	}
}

func (r *Repository) syncSale(ctx context.Context, set models.SalesSettings, inv models.SecondaryInvoice, cols []models.Collection, rets []models.OutletReturn, last models.FinanceSale, send FinanceSender) (bool, error) {
	booked := last.Digest != "" // Finance already holds it
	if !booked {
		if !isConfirmedInvoice(inv.Status) {
			return false, nil // a draft is not a sale, and a void one never became one
		}
		if dateOnly(inv.Date) < set.FinanceFrom {
			return false, r.saveFinanceSale(ctx, last, models.FinanceSale{InvoiceID: inv.ID, Status: FinanceNotSent, Reason: "dated before " + set.FinanceFrom})
		}
	}
	customer := last.CustomerCode
	if !booked {
		code, status, reason, err := r.financeCustomer(set, inv.OutletID)
		if err != nil {
			return false, err
		}
		if status != FinanceSent {
			return false, r.saveFinanceSale(ctx, last, models.FinanceSale{InvoiceID: inv.ID, Status: status, Reason: reason})
		}
		customer = code
	}
	state := financeSaleState(set, inv, customer, cols, rets)
	digest := saleDigest(state)
	if digest == last.Digest {
		// Nothing new to tell; a change that was waiting has been undone.
		next := last
		next.Status, next.Reason = FinanceSent, ""
		return false, r.saveFinanceSale(ctx, last, next)
	}
	// Which account money went into is the admins' choice, never a default. What
	// Finance already holds stays as it is until they make it.
	if method := unplacedPayment(state); method != "" {
		next := last
		next.InvoiceID, next.Status = inv.ID, FinanceWaiting
		next.Reason = "choose in Sales settings which Finance account " + strings.ReplaceAll(method, "_", " ") + " payments go into"
		return false, r.saveFinanceSale(ctx, last, next)
	}
	at := now()
	// Finer than now(), which keeps whole seconds: two changes made in the same
	// second must still arrive in order.
	state.Revision = max(time.Now().UnixMicro(), last.Revision+1)
	if err := send(ctx, state); err != nil {
		return false, err
	}
	return true, r.saveFinanceSale(ctx, last, models.FinanceSale{InvoiceID: inv.ID, Status: FinanceSent, CustomerCode: customer, Digest: digest, Revision: state.Revision, SentAt: &at})
}

func (r *Repository) saveFinanceSale(ctx context.Context, was, next models.FinanceSale) error {
	if was.Status == next.Status && was.Reason == next.Reason && was.Digest == next.Digest {
		return nil
	}
	if r.pool == nil {
		r.salesMem.mu.Lock()
		defer r.salesMem.mu.Unlock()
		if r.salesMem.sales == nil {
			r.salesMem.sales = map[string]models.FinanceSale{}
		}
		r.salesMem.sales[next.InvoiceID] = next
		return nil
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO dms_finance_sales (invoice_id, status, reason, customer_code, digest, revision, sent_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW())
		ON CONFLICT (invoice_id) DO UPDATE SET status = EXCLUDED.status, reason = EXCLUDED.reason,
			customer_code = EXCLUDED.customer_code, digest = EXCLUDED.digest, revision = EXCLUDED.revision, sent_at = EXCLUDED.sent_at, updated_at = NOW()`,
		next.InvoiceID, next.Status, next.Reason, next.CustomerCode, next.Digest, next.Revision, next.SentAt)
	return err
}

// FinanceSales is what Finance was told, by invoice.
func (r *Repository) FinanceSales(ctx context.Context) (map[string]models.FinanceSale, error) {
	out := map[string]models.FinanceSale{}
	if r.pool == nil {
		r.salesMem.mu.Lock()
		defer r.salesMem.mu.Unlock()
		for k, v := range r.salesMem.sales {
			out[k] = v
		}
		return out, nil
	}
	rows, err := r.pool.Query(ctx, `SELECT invoice_id, status, reason, customer_code, digest, revision, sent_at FROM dms_finance_sales`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f models.FinanceSale
		if err := rows.Scan(&f.InvoiceID, &f.Status, &f.Reason, &f.CustomerCode, &f.Digest, &f.Revision, &f.SentAt); err != nil {
			return nil, err
		}
		out[f.InvoiceID] = f
	}
	return out, rows.Err()
}

// GetCollection and GetOutletReturn read one document.
func (r *Repository) GetCollection(id string) (models.Collection, error) {
	return r.secondary().collects.get(r.bg(), id)
}

func (r *Repository) GetOutletReturn(id string) (models.OutletReturn, error) {
	return r.secondary().returns.get(r.bg(), id)
}
