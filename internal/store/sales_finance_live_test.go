package store

import (
	"context"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

// Settings, a taxed invoice and what Finance was told survive in Postgres.
func TestSalesFinanceLive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)
	clean := func() {
		for _, q := range []string{
			`DELETE FROM dms_finance_sales`, `DELETE FROM dms_sales_settings`,
			`DELETE FROM dms_distributors WHERE name LIKE 'SF-test %'`,
		} {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Error(err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
	if set, err := r.SalesSettings(ctx); err != nil || set.TaxFromFinance || set.SendToFinance {
		t.Fatalf("everything starts off: %+v %v", set, err)
	}
	taxOn(t, r, true)
	d, err := r.CreateDistributor(models.DistributorInput{Name: "SF-test A", FinanceCustomerCode: "CUS-SF1", SalesOwner: "own"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.GetDistributor(d.ID); err != nil || got.SalesOwner != "own" {
		t.Fatalf("%+v %v", got, err)
	}
	shop, err := r.CreateOutlet(models.OutletInput{Name: "SF-test shop", Channel: "Kiosk", DistributorID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM dms_outlets WHERE id = $1`, shop.ID) })
	financeOn(t, r, "")
	inv, err := r.CreateSecondaryInvoice(shopSale(shop.ID, lines(twoLines)...))
	if err != nil {
		t.Fatal(err)
	}
	if inv, err = r.GetSecondaryInvoice(inv.ID); err != nil || inv.TaxUGX != 3_600 || inv.Lines[0].TaxCode != "STD18" || !inv.TaxedByFinance {
		t.Fatalf("%+v %v", inv, err)
	}
	box := &outboxSpy{}
	if _, err := r.SyncFinanceSales(ctx, box.send); err != nil {
		t.Fatal(err)
	}
	if n, err := r.SyncFinanceSales(ctx, box.send); err != nil || n != 0 {
		t.Fatalf("sent again: %d %v", n, err)
	}
	sales, err := r.FinanceSales(ctx)
	if err != nil || sales[inv.ID].Status != FinanceSent || sales[inv.ID].CustomerCode != "CUS-SF1" || sales[inv.ID].SentAt == nil {
		t.Fatalf("%+v %v", sales[inv.ID], err)
	}
	inv.Status = "void"
	if _, err := r.UpdateSecondaryInvoice(inv.ID, SecondaryInvoiceInput{SecondaryInvoice: inv}); err != nil {
		t.Fatal(err)
	}
	if err := r.SyncFinanceSale(ctx, inv.ID, box.send); err != nil || !box.sent[len(box.sent)-1].Void {
		t.Fatalf("the void did not go: %v", err)
	}
}
