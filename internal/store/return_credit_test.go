package store

import (
	"strings"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

func TestReturnIsCreditedAtItsOwnPrice(t *testing.T) {
	r, inv := returnLimitRepo(t)
	for _, c := range []struct {
		item      string
		qty, want float64
	}{
		{"sku-1", 2, 10_000},
		{"SKU-2", 1, 2_500},
		{"", 1, 4_062.5}, // no product named: the invoice's average price
	} {
		got, err := r.CreateOutletReturn(ret(inv, c.item, c.qty))
		if err != nil {
			t.Fatal(err)
		}
		if got.CreditAmountUGX != c.want {
			t.Fatalf("%v of %q credited %v, want %v", c.qty, c.item, got.CreditAmountUGX, c.want)
		}
	}
	// An amount someone typed is kept.
	in := ret(inv, "SKU-2", 1)
	in.CreditAmountUGX = 1_000
	if got, err := r.CreateOutletReturn(in); err != nil || got.CreditAmountUGX != 1_000 {
		t.Fatalf("typed credit: %v %v", got.CreditAmountUGX, err)
	}
}

func TestReturnCreditWithFreeUnitsStopsAtTheLineValue(t *testing.T) {
	r, inv := returnLimitRepo(t)
	free, err := r.CreateSecondaryInvoice(SecondaryInvoiceInput{SecondaryInvoice: models.SecondaryInvoice{
		Date: "2026-12-26", OutletID: inv.OutletID, PaymentTerms: "Cash on delivery", Status: "invoiced",
		Lines: []models.SecondaryInvoiceLine{
			{ItemID: "SKU-1", Quantity: 10, RewardQty: 1, UnitPriceUGX: 5_000},
			{ItemID: "SKU-2", Quantity: 6, UnitPriceUGX: 2_500},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ qty, want float64 }{{9, 45_000}, {2, 5_000}} {
		got, err := r.CreateOutletReturn(ret(free, "SKU-1", c.qty))
		if err != nil || got.CreditAmountUGX != c.want {
			t.Fatalf("return %v: credited %v, want %v (%v)", c.qty, got.CreditAmountUGX, c.want, err)
		}
	}
	if got, _ := r.GetSecondaryInvoice(free.ID); got.OutstandingUGX != 15_000 {
		t.Fatalf("the other line should still be owed: %v", got.OutstandingUGX)
	}
}

func TestInvoiceWithReturnsIsNotDeleted(t *testing.T) {
	r, inv := returnLimitRepo(t)
	got, err := r.CreateOutletReturn(ret(inv, "SKU-1", 2))
	if err != nil {
		t.Fatal(err)
	}
	inv.Status = "void"
	if _, err := r.UpdateSecondaryInvoice(inv.ID, SecondaryInvoiceInput{SecondaryInvoice: inv}); err != nil {
		t.Fatal(err)
	}
	err = r.DeleteSecondaryInvoice(inv.ID)
	wantConflict(t, "delete with an open return", err)
	if !strings.Contains(err.Error(), got.ID) {
		t.Fatalf("the refusal should name the return: %v", err)
	}
	got.Status = "cancelled"
	if _, err := r.UpdateOutletReturn(got.ID, got); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteSecondaryInvoice(inv.ID); err != nil {
		t.Fatalf("with its returns cancelled the invoice can go: %v", err)
	}
}

func TestReturnWhoseInvoiceIsGoneCanBeCancelled(t *testing.T) {
	r, inv := returnLimitRepo(t)
	got, err := r.CreateOutletReturn(ret(inv, "SKU-1", 2))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.secondary().invoices.delete(r.bg(), inv.ID); err != nil {
		t.Fatal(err)
	}
	got.Notes = "still counted"
	if _, err := r.UpdateOutletReturn(got.ID, got); err == nil {
		t.Fatal("any other edit still needs the invoice")
	}
	got.Status = "Cancelled"
	if _, err := r.UpdateOutletReturn(got.ID, got); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := r.DeleteOutletReturn(got.ID); err != nil {
		t.Fatal(err)
	}
	// A new one still needs a real invoice.
	in := ret(inv, "SKU-1", 1)
	in.Status = "cancelled"
	if _, err := r.CreateOutletReturn(in); err == nil {
		t.Fatal("a new return on a missing invoice was saved")
	}
}
