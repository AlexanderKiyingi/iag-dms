package store

import (
	"context"
	"errors"
	"strings"

	"github.com/iag/dms/backend/internal/models"
)

// ErrTaxUnavailable: Finance could not be asked for its tax codes.
var ErrTaxUnavailable = errors.New("Finance can't be reached, so the tax can't be worked out; try again shortly")

// TaxSource reads tax from Finance, which owns the codes, the rates and each
// product's code. Distribution keeps no list of its own.
type TaxSource interface {
	// TaxCodes are the active codes a sale can use.
	TaxCodes(ctx context.Context) ([]models.TaxCode, error)
	// ProductTaxCodes maps each product (lower case) to its tax code. A product
	// Finance does not have, or has no code on, is left out.
	ProductTaxCodes(ctx context.Context, products []string) (map[string]string, error)
}

// SetTaxSource connects Finance's tax codes.
func (r *Repository) SetTaxSource(s TaxSource) { r.tax = s }

// TaxCodes lists Finance's codes for the settings page.
func (r *Repository) TaxCodes(ctx context.Context) ([]models.TaxCode, error) {
	if r.tax == nil {
		return nil, ErrTaxUnavailable
	}
	return r.tax.TaxCodes(ctx)
}

func findTaxCode(codes []models.TaxCode, code string) (models.TaxCode, bool) {
	for _, c := range codes {
		if lower(c.Code) == lower(code) {
			return c, true
		}
	}
	return models.TaxCode{}, false
}

// splitTax works out one line. entered is quantity × price as typed: with
// prices that include tax the tax is inside it, otherwise it is added on top.
func splitTax(entered, ratePct float64, included bool) (net, tax, total float64) {
	if included {
		tax = round2(entered * ratePct / (100 + ratePct))
		return round2(entered - tax), tax, round2(entered)
	}
	tax = round2(entered * ratePct / 100)
	return round2(entered), tax, round2(entered + tax)
}

// sameLines reports whether two invoices sell the same things at the same
// prices, so the tax already on one still holds for the other.
func sameLines(a, b []models.SecondaryInvoiceLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if lower(a[i].ItemID) != lower(b[i].ItemID) || round2(a[i].Quantity) != round2(b[i].Quantity) ||
			round2(a[i].UnitPriceUGX) != round2(b[i].UnitPriceUGX) || round2(a[i].AmountUGX) != round2(b[i].AmountUGX) {
			return false
		}
	}
	return true
}

// applySalesTax puts tax on an invoice that normaliseSecondaryInvoice has just
// totalled. The figures are always worked out here: what the caller sent for
// them is dropped. A confirmed invoice keeps the tax it was issued with, so a
// rate Finance changes later never rewrites history.
func (r *Repository) applySalesTax(ctx context.Context, in *models.SecondaryInvoice, existing *models.SecondaryInvoice) error {
	in.Finance = nil
	in.TaxedByFinance, in.PricesIncludeTax, in.NetUGX = false, false, 0
	// A copy: the caller may still hold the lines of the stored invoice.
	in.Lines = append([]models.SecondaryInvoiceLine(nil), in.Lines...)
	for i := range in.Lines {
		l := &in.Lines[i]
		l.TaxCode, l.TaxRatePct, l.NetUGX, l.TaxUGX, l.TotalUGX = "", 0, 0, 0, 0
	}
	issued := existing != nil && isConfirmedInvoice(existing.Status)
	if issued && !existing.TaxedByFinance {
		return nil
	}
	if !issued {
		set, err := r.SalesSettings(ctx)
		if err != nil {
			return err
		}
		if !set.TaxFromFinance || set.PricesIncludeTax == nil {
			return nil
		}
	}
	if len(in.Lines) == 0 {
		if in.Quantity <= 0 || in.UnitPriceUGX <= 0 {
			return nil // refused by the caller: no quantity or price
		}
		in.Lines = []models.SecondaryInvoiceLine{{
			ItemID: strings.TrimSpace(in.ItemID), Quantity: in.Quantity, Batch: in.Batch,
			UnitPriceUGX: in.UnitPriceUGX, AmountUGX: round2(in.Quantity * in.UnitPriceUGX),
		}}
	}
	if issued {
		if !sameLines(in.Lines, existing.Lines) {
			return conflictf("invoice %s is confirmed; its products and prices are not edited — raise a return instead", existing.ID)
		}
		for i := range in.Lines {
			was := existing.Lines[i]
			l := &in.Lines[i]
			l.TaxCode, l.TaxRatePct, l.NetUGX, l.TaxUGX, l.TotalUGX = was.TaxCode, was.TaxRatePct, was.NetUGX, was.TaxUGX, was.TotalUGX
		}
		in.PricesIncludeTax = existing.PricesIncludeTax
	} else if err := r.taxLines(ctx, in); err != nil {
		return err
	}
	var net, tax, total float64
	for _, l := range in.Lines {
		net, tax, total = net+l.NetUGX, tax+l.TaxUGX, total+l.TotalUGX
	}
	in.NetUGX, in.TaxUGX, in.AmountUGX = round2(net), round2(tax), round2(total)
	in.TaxedByFinance = true
	return nil
}

func (r *Repository) taxLines(ctx context.Context, in *models.SecondaryInvoice) error {
	set, err := r.SalesSettings(ctx)
	if err != nil {
		return err
	}
	codes, err := r.TaxCodes(ctx)
	if err != nil {
		return err
	}
	products := make([]string, 0, len(in.Lines))
	for _, l := range in.Lines {
		if strings.TrimSpace(l.ItemID) == "" {
			return invalid("choose a product, so its tax can be worked out")
		}
		products = append(products, l.ItemID)
	}
	byProduct, err := r.tax.ProductTaxCodes(ctx, products)
	if err != nil {
		return err
	}
	in.PricesIncludeTax = *set.PricesIncludeTax
	for i := range in.Lines {
		l := &in.Lines[i]
		code := byProduct[lower(l.ItemID)]
		if code == "" {
			code = set.DefaultTaxCode
		}
		if code == "" {
			return conflictf("%s has no tax code in Finance; ask Finance to set one, or choose a default in Sales settings", l.ItemID)
		}
		tc, ok := findTaxCode(codes, code)
		if !ok {
			return conflictf("tax code %s on %s can't be used for a sale; ask Finance to check it", code, l.ItemID)
		}
		l.TaxCode, l.TaxRatePct = tc.Code, tc.RatePct
		l.NetUGX, l.TaxUGX, l.TotalUGX = splitTax(l.AmountUGX, tc.RatePct, in.PricesIncludeTax)
	}
	return nil
}

// PreviewInvoiceTax works out the tax a new invoice with these lines would carry.
func (r *Repository) PreviewInvoiceTax(ctx context.Context, lines []models.SecondaryInvoiceLine) (models.SecondaryInvoice, error) {
	inv := models.SecondaryInvoice{Lines: lines}
	if err := normaliseSecondaryInvoice(&inv); err != nil {
		return inv, err
	}
	err := r.applySalesTax(ctx, &inv, nil)
	return inv, err
}
