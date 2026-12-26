package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

// An invoice for 10 of SKU-1 at 5,000 and 6 of SKU-2 at 2,500: 65,000.
func returnLimitRepo(t *testing.T) (*Repository, models.SecondaryInvoice) {
	t.Helper()
	r, credit, _ := deskRepo(t)
	inv, err := r.CreateSecondaryInvoice(SecondaryInvoiceInput{SecondaryInvoice: models.SecondaryInvoice{
		Date: "2026-12-26", OutletID: credit.ID, PaymentTerms: "7 days", Status: "invoiced",
		Lines: []models.SecondaryInvoiceLine{
			{ItemID: "SKU-1", Quantity: 10, UnitPriceUGX: 5_000},
			{ItemID: "SKU-2", Quantity: 6, UnitPriceUGX: 2_500},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return r, inv
}

func ret(inv models.SecondaryInvoice, item string, qty float64) models.OutletReturn {
	return models.OutletReturn{Date: "2026-12-26", InvoiceID: inv.ID, ItemID: item, Quantity: qty, Reason: "expired", Status: "credited"}
}

func wantConflict(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("%s: want a refusal, got %v", what, err)
	}
}

func TestReturnCannotExceedInvoice(t *testing.T) {
	r, inv := returnLimitRepo(t)
	// The live case: 50 units on an invoice of 16, item not named on it.
	_, err := r.CreateOutletReturn(ret(inv, "Fuel", 50))
	wantConflict(t, "50 of 16", err)
	_, err = r.CreateOutletReturn(ret(inv, "sku-2", 7))
	wantConflict(t, "7 of a 6-unit line", err)
	if got, _ := r.GetSecondaryInvoice(inv.ID); got.OutstandingUGX != 65_000 || got.Status != "invoiced" {
		t.Fatalf("a refused return changed the invoice: %+v", got)
	}

	first, err := r.CreateOutletReturn(ret(inv, "SKU-2", 4))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.CreateOutletReturn(ret(inv, "SKU-2", 3))
	wantConflict(t, "4 + 3 of 6", err)
	if _, err = r.CreateOutletReturn(ret(inv, "SKU-1", 10)); err != nil {
		t.Fatalf("another line's returns must not use up this one: %v", err)
	}

	// Cancelling frees the units again.
	first.Status = "cancelled"
	if _, err = r.UpdateOutletReturn(first.ID, first); err != nil {
		t.Fatal(err)
	}
	if _, err = r.CreateOutletReturn(ret(inv, "SKU-2", 6)); err != nil {
		t.Fatalf("the whole line should be returnable after the cancel: %v", err)
	}
	// ...and reopening the cancelled one is then too much.
	first.Status = "credited"
	_, err = r.UpdateOutletReturn(first.ID, first)
	wantConflict(t, "reopen past the limit", err)
}

func TestReturnEditDoesNotCountItself(t *testing.T) {
	r, inv := returnLimitRepo(t)
	in := ret(inv, "SKU-1", 10)
	in.Status = "received"
	got, err := r.CreateOutletReturn(in)
	if err != nil {
		t.Fatal(err)
	}
	got.Notes = "counted"
	if _, err := r.UpdateOutletReturn(got.ID, got); err != nil {
		t.Fatalf("editing a full return: %v", err)
	}
	got.Quantity = 11
	_, err = r.UpdateOutletReturn(got.ID, got)
	wantConflict(t, "raise 10 to 11", err)
}

func TestReturnCreditCannotExceedInvoiceValue(t *testing.T) {
	r, inv := returnLimitRepo(t)
	in := ret(inv, "SKU-1", 1)
	in.CreditAmountUGX = 65_001
	_, err := r.CreateOutletReturn(in)
	wantConflict(t, "credit above the invoice", err)
	in.CreditAmountUGX = 60_000
	if _, err := r.CreateOutletReturn(in); err != nil {
		t.Fatal(err)
	}
	in.CreditAmountUGX = 5_001
	_, err = r.CreateOutletReturn(in)
	wantConflict(t, "second credit past the value", err)
}

func TestReturnMustNameAnInvoicedProduct(t *testing.T) {
	r, inv := returnLimitRepo(t)
	_, err := r.CreateOutletReturn(ret(inv, "Fuel", 1))
	wantConflict(t, "a product not on the invoice", err)
	if msg := err.Error(); !strings.Contains(msg, "Fuel is not on invoice") || !strings.Contains(msg, "SKU-1, SKU-2") {
		t.Fatalf("the refusal should name the product and what was invoiced: %s", msg)
	}
	if _, err = r.CreateOutletReturn(ret(inv, " sku-1 ", 1)); err != nil {
		t.Fatalf("case and spaces should not matter: %v", err)
	}
	if _, err = r.CreateOutletReturn(ret(inv, "", 1)); err != nil {
		t.Fatalf("a return with no product is still capped by the total only: %v", err)
	}

	// One stored before the rule can be credited, but not renamed to another stranger.
	old := ret(inv, "Coffee 500g", 1)
	old.ID, old.OutletID, old.Status = "RET-OLD", inv.OutletID, "received"
	if err := r.secondary().returns.insert(r.bg(), old); err != nil {
		t.Fatal(err)
	}
	old.ItemID = "Tea"
	_, err = r.UpdateOutletReturn(old.ID, old)
	wantConflict(t, "rename to another product", err)
	old.ItemID, old.Status = "Coffee 500g", "credited"
	if _, err = r.UpdateOutletReturn(old.ID, old); err != nil {
		t.Fatalf("crediting an older return: %v", err)
	}
}
