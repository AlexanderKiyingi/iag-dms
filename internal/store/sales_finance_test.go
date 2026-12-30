package store

import (
	"context"
	"errors"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

type fakeTax struct {
	codes    []models.TaxCode
	products map[string]string
	down     bool
}

func (f *fakeTax) TaxCodes(context.Context) ([]models.TaxCode, error) {
	if f.down {
		return nil, ErrTaxUnavailable
	}
	return f.codes, nil
}

func (f *fakeTax) ProductTaxCodes(_ context.Context, _ []string) (map[string]string, error) {
	return f.products, nil
}

func yesNo(b bool) *bool { return &b }

// taxDesk: SKU-1 is standard rated, SKU-2 exempt, SKU-3 unknown to Finance.
func taxDesk(t *testing.T, included bool) (*Repository, models.Outlet, *fakeTax) {
	t.Helper()
	r, credit, _ := deskRepo(t)
	return r, credit, taxOn(t, r, included)
}

func taxOn(t *testing.T, r *Repository, included bool) *fakeTax {
	t.Helper()
	tax := &fakeTax{
		codes:    []models.TaxCode{{Code: "STD18", RatePct: 18}, {Code: "EXEMPT"}},
		products: map[string]string{"sku-1": "STD18", "sku-2": "EXEMPT"},
	}
	r.SetTaxSource(tax)
	if _, err := r.SaveSalesSettings(context.Background(), models.SalesSettings{TaxFromFinance: true, PricesIncludeTax: yesNo(included)}, "admin"); err != nil {
		t.Fatal(err)
	}
	return tax
}

func shopSale(outlet string, lines ...models.SecondaryInvoiceLine) SecondaryInvoiceInput {
	return SecondaryInvoiceInput{SecondaryInvoice: models.SecondaryInvoice{
		Date: "2026-12-27", OutletID: outlet, PaymentTerms: "Cash on delivery", Status: "invoiced", Lines: lines,
	}}
}

var twoLines = []models.SecondaryInvoiceLine{
	{ItemID: "SKU-1", Quantity: 2, UnitPriceUGX: 11_800},
	{ItemID: "SKU-2", Quantity: 1, UnitPriceUGX: 5_000},
}

func lines(l []models.SecondaryInvoiceLine) []models.SecondaryInvoiceLine {
	return append([]models.SecondaryInvoiceLine{}, l...)
}

func TestTaxComesFromFinance(t *testing.T) {
	for _, c := range []struct {
		included         bool
		net, tax, amount float64
	}{{true, 25_000, 3_600, 28_600}, {false, 28_600, 4_248, 32_848}} {
		r, shop, _ := taxDesk(t, c.included)
		in := shopSale(shop.ID, lines(twoLines)...)
		in.TaxUGX, in.Lines[0].TaxRatePct, in.Lines[0].TotalUGX = 1, 99, 1 // what a caller sends is ignored
		inv, err := r.CreateSecondaryInvoice(in)
		if err != nil {
			t.Fatal(err)
		}
		if inv.NetUGX != c.net || inv.TaxUGX != c.tax || inv.AmountUGX != c.amount || inv.OutstandingUGX != c.amount {
			t.Fatalf("included=%v: net %v tax %v amount %v owed %v", c.included, inv.NetUGX, inv.TaxUGX, inv.AmountUGX, inv.OutstandingUGX)
		}
		if inv.Lines[0].TaxCode != "STD18" || inv.Lines[0].TaxRatePct != 18 || inv.Lines[1].TaxCode != "EXEMPT" {
			t.Fatalf("codes: %+v", inv.Lines)
		}
	}
}

func TestTaxNeedsACodeOrADefault(t *testing.T) {
	r, shop, tax := taxDesk(t, true)
	sale := func() error {
		_, err := r.CreateSecondaryInvoice(shopSale(shop.ID, models.SecondaryInvoiceLine{ItemID: "SKU-3", Quantity: 1, UnitPriceUGX: 1_180}))
		return err
	}
	wantConflict(t, "no code and no default", sale())
	set := models.SalesSettings{TaxFromFinance: true, PricesIncludeTax: yesNo(true), DefaultTaxCode: "NOPE"}
	if _, err := r.SaveSalesSettings(context.Background(), set, "a"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("a default Finance does not have: %v", err)
	}
	set.DefaultTaxCode = "std18"
	if _, err := r.SaveSalesSettings(context.Background(), set, "a"); err != nil {
		t.Fatal(err)
	}
	if err := sale(); err != nil {
		t.Fatalf("the default should apply: %v", err)
	}
	tax.down = true
	if err := sale(); !errors.Is(err, ErrTaxUnavailable) {
		t.Fatalf("with Finance unreachable the invoice must not go out untaxed: %v", err)
	}
	if _, err := r.SaveSalesSettings(context.Background(), models.SalesSettings{TaxFromFinance: true}, "a"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("whether prices include tax has to be chosen: %v", err)
	}
}

func TestIssuedInvoiceKeepsItsTax(t *testing.T) {
	r, shop, tax := taxDesk(t, false)
	inv, err := r.CreateSecondaryInvoice(shopSale(shop.ID, lines(twoLines)...))
	if err != nil {
		t.Fatal(err)
	}
	tax.codes[0].RatePct = 20
	inv.Notes = "left at the counter"
	got, err := r.UpdateSecondaryInvoice(inv.ID, SecondaryInvoiceInput{SecondaryInvoice: inv})
	if err != nil || got.TaxUGX != inv.TaxUGX || got.AmountUGX != inv.AmountUGX {
		t.Fatalf("a rate change rewrote an issued invoice: %v %+v", err, got)
	}
	// Switching tax off later does not strip it either.
	if _, err := r.SaveSalesSettings(context.Background(), models.SalesSettings{}, "a"); err != nil {
		t.Fatal(err)
	}
	if got, err = r.UpdateSecondaryInvoice(inv.ID, SecondaryInvoiceInput{SecondaryInvoice: inv}); err != nil || got.TaxUGX != inv.TaxUGX {
		t.Fatalf("switching tax off: %v %v", err, got.TaxUGX)
	}
	changed := inv
	changed.Lines = lines(inv.Lines)
	changed.Lines[0].ItemID = "SKU-2"
	_, err = r.UpdateSecondaryInvoice(inv.ID, SecondaryInvoiceInput{SecondaryInvoice: changed})
	wantConflict(t, "swapping the product on an issued invoice", err)
	// A return is credited at what the shop paid, tax included.
	back, err := r.CreateOutletReturn(models.OutletReturn{Date: "2026-12-27", InvoiceID: inv.ID, ItemID: "SKU-1", Quantity: 1, Reason: "expired", Status: "credited"})
	if err != nil || back.CreditAmountUGX != 13_924 {
		t.Fatalf("credit %v %v", back.CreditAmountUGX, err)
	}
}

func TestNothingChangesWhileTaxIsOff(t *testing.T) {
	r, shop, _ := deskRepo(t)
	in := shopSale(shop.ID, lines(twoLines)...)
	in.TaxUGX = 500
	inv, err := r.CreateSecondaryInvoice(in)
	if err != nil || inv.AmountUGX != 28_600 || inv.TaxUGX != 500 || inv.TaxedByFinance || inv.Lines[0].TotalUGX != 0 {
		t.Fatalf("%v %+v", err, inv)
	}
}

type outboxSpy struct {
	sent []models.FinanceSaleState
	fail bool
}

func (o *outboxSpy) send(_ context.Context, s models.FinanceSaleState) error {
	if o.fail {
		return errors.New("outbox down")
	}
	o.sent = append(o.sent, s)
	return nil
}

func financeOn(t *testing.T, r *Repository, owner string) {
	t.Helper()
	set, err := r.SalesSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	set.SendToFinance, set.FinanceFrom, set.DefaultSalesOwner = true, "2026-12-01", owner
	set.PaymentAccounts = map[string]string{"cash": "1010", "Mobile money": "1020"}
	if _, err := r.SaveSalesSettings(context.Background(), set, "admin"); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyOwnSalesGoToFinance(t *testing.T) {
	ctx := context.Background()
	r, shop, _ := taxDesk(t, true)
	inv, err := r.CreateSecondaryInvoice(shopSale(shop.ID, lines(twoLines)...))
	if err != nil {
		t.Fatal(err)
	}
	box := &outboxSpy{}
	sync := func(want string) models.FinanceSale {
		t.Helper()
		if err := r.SyncFinanceSale(ctx, inv.ID, box.send); err != nil {
			t.Fatal(err)
		}
		got, _ := r.FinanceSales(ctx)
		if got[inv.ID].Status != want {
			t.Fatalf("want %q, got %+v", want, got[inv.ID])
		}
		return got[inv.ID]
	}
	sync("") // switched off
	financeOn(t, r, "")
	sync(FinanceWaiting) // nobody said whose sales these are
	financeOn(t, r, models.SalesIndependent)
	sync(FinanceNotSent)
	own, code := models.SalesOwn, "CUST-9"
	if _, err := r.PatchDistributor(shop.DistributorID, models.DistributorPatch{SalesOwner: &own}); err != nil {
		t.Fatal(err)
	}
	sync(FinanceWaiting) // no Finance customer yet
	if len(box.sent) != 0 {
		t.Fatalf("sent too early: %+v", box.sent)
	}
	if _, err := r.PatchDistributor(shop.DistributorID, models.DistributorPatch{FinanceCustomerCode: &code}); err != nil {
		t.Fatal(err)
	}
	box.fail = true
	if err := r.SyncFinanceSale(ctx, inv.ID, box.send); err == nil {
		t.Fatal("a message that was not stored must be reported")
	}
	box.fail = false
	if n, err := r.SyncFinanceSales(ctx, box.send); err != nil || n != 1 {
		t.Fatalf("the sweep should send what was missed: %d %v", n, err)
	}
	if n, _ := r.SyncFinanceSales(ctx, box.send); n != 0 {
		t.Fatalf("an unchanged sale was sent again: %d", n)
	}
	s := box.sent[0]
	if s.CustomerCode != code || s.Total != 28_600 || s.Tax != 3_600 || len(s.Lines) != 2 || s.Lines[0].TaxCode != "STD18" || s.Lines[0].Net != 20_000 {
		t.Fatalf("state: %+v", s)
	}

	col, err := r.CreateCollection(models.Collection{Date: "2026-12-27", InvoiceID: inv.ID, AmountUGX: 6_000, Method: "mobile money"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.CreateOutletReturn(models.OutletReturn{Date: "2026-12-27", InvoiceID: inv.ID, ItemID: "SKU-1", Quantity: 1, Reason: "expired", Status: "credited"}); err != nil {
		t.Fatal(err)
	}
	sync(FinanceSent)
	s = box.sent[len(box.sent)-1]
	if len(s.Payments) != 1 || s.Payments[0].CashAccount != "1020" || len(s.Credits) != 1 || s.Credits[0].Amount != 11_800 || s.Credits[0].Tax != 1_800 {
		t.Fatalf("state: %+v", s)
	}
	col.Status = "void"
	if _, err := r.UpdateCollection(col.ID, col); err != nil {
		t.Fatal(err)
	}
	// Making the distributor independent later still keeps this sale up to date.
	other := models.SalesIndependent
	if _, err := r.PatchDistributor(shop.DistributorID, models.DistributorPatch{SalesOwner: &other}); err != nil {
		t.Fatal(err)
	}
	sync(FinanceSent)
	if s = box.sent[len(box.sent)-1]; len(s.Payments) != 0 {
		t.Fatalf("the voided payment is still there: %+v", s)
	}
	for i := 1; i < len(box.sent); i++ {
		if box.sent[i].Revision <= box.sent[i-1].Revision {
			t.Fatal("every change needs a later revision")
		}
	}
}

func TestOldAndUnconfirmedSalesStayOut(t *testing.T) {
	r, shop, _ := deskRepo(t)
	financeOn(t, r, models.SalesOwn)
	code := "CUST-9"
	if _, err := r.PatchDistributor(shop.DistributorID, models.DistributorPatch{FinanceCustomerCode: &code}); err != nil {
		t.Fatal(err)
	}
	old, draft := shopSale(shop.ID, lines(twoLines)...), shopSale(shop.ID, lines(twoLines)...)
	old.Date, draft.Status = "2026-11-30", "draft"
	for _, in := range []SecondaryInvoiceInput{old, draft} {
		if _, err := r.CreateSecondaryInvoice(in); err != nil {
			t.Fatal(err)
		}
	}
	box := &outboxSpy{}
	if n, err := r.SyncFinanceSales(context.Background(), box.send); err != nil || n != 0 {
		t.Fatalf("sent %d %v", n, err)
	}
}

// Money is never put in an account nobody chose: the sale waits and says why.
func TestAPaymentWaitsForItsAccount(t *testing.T) {
	ctx := context.Background()
	r, shop, _ := deskRepo(t)
	financeOn(t, r, models.SalesOwn)
	code := "CUST-9"
	if _, err := r.PatchDistributor(shop.DistributorID, models.DistributorPatch{FinanceCustomerCode: &code}); err != nil {
		t.Fatal(err)
	}
	inv, err := r.CreateSecondaryInvoice(shopSale(shop.ID, lines(twoLines)...))
	if err != nil {
		t.Fatal(err)
	}
	box := &outboxSpy{}
	sweep := func(sent int, status string) models.FinanceSale {
		t.Helper()
		n, err := r.SyncFinanceSales(ctx, box.send)
		got, _ := r.FinanceSales(ctx)
		if err != nil || n != sent || got[inv.ID].Status != status {
			t.Fatalf("sent %d %v, %+v", n, err, got[inv.ID])
		}
		return got[inv.ID]
	}
	sweep(1, FinanceSent)
	pay := func() models.Collection {
		t.Helper()
		col, err := r.CreateCollection(models.Collection{Date: "2026-12-27", InvoiceID: inv.ID, AmountUGX: 6_000, Method: "bank transfer"})
		if err != nil {
			t.Fatal(err)
		}
		return col
	}
	col := pay()
	if got := sweep(0, FinanceWaiting); got.Reason != "choose in Sales settings which Finance account bank transfer payments go into" || got.CustomerCode != code || got.SentAt == nil {
		t.Fatalf("%+v", got)
	}
	// Undoing the payment leaves nothing to wait for.
	col.Status = "void"
	if _, err := r.UpdateCollection(col.ID, col); err != nil {
		t.Fatal(err)
	}
	if got := sweep(0, FinanceSent); got.Reason != "" {
		t.Fatalf("%+v", got)
	}
	pay()
	sweep(0, FinanceWaiting)
	set, _ := r.SalesSettings(ctx)
	set.PaymentAccounts["bank_transfer"] = "1030"
	if _, err := r.SaveSalesSettings(ctx, set, "admin"); err != nil {
		t.Fatal(err)
	}
	sweep(1, FinanceSent)
	if p := box.sent[len(box.sent)-1].Payments; len(p) != 1 || p[0].CashAccount != "1030" {
		t.Fatalf("%+v", p)
	}
}
