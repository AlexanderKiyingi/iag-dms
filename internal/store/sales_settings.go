package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/iag/dms/backend/internal/models"
)

type salesMemory struct {
	mu       sync.Mutex
	settings models.SalesSettings
	sales    map[string]models.FinanceSale
}

// PaymentMethods are the ways a collection can be paid.
var PaymentMethods = []string{"cash", "mobile_money", "bank_transfer", "cheque"}

func salesOwner(raw string) (string, error) {
	switch v := lower(raw); v {
	case "", models.SalesOwn, models.SalesIndependent:
		return v, nil
	}
	return "", invalid("whose sales it makes must be \"own\", \"independent\" or empty")
}

// SalesSettings reads the current choices; never saved means all off.
func (r *Repository) SalesSettings(ctx context.Context) (models.SalesSettings, error) {
	if r.pool == nil {
		r.salesMem.mu.Lock()
		defer r.salesMem.mu.Unlock()
		return r.salesMem.settings, nil
	}
	var s models.SalesSettings
	var doc []byte
	var by string
	var at time.Time
	err := r.pool.QueryRow(ctx, `SELECT doc, updated_by, updated_at FROM dms_sales_settings WHERE id = 1`).Scan(&doc, &by, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(doc, &s); err != nil {
		return s, err
	}
	s.UpdatedBy, s.UpdatedAt = by, &at
	return s, nil
}

// SaveSalesSettings checks and stores the choices.
func (r *Repository) SaveSalesSettings(ctx context.Context, in models.SalesSettings, actor string) (models.SalesSettings, error) {
	in.DefaultTaxCode = strings.TrimSpace(in.DefaultTaxCode)
	owner, err := salesOwner(in.DefaultSalesOwner)
	if err != nil {
		return in, err
	}
	in.DefaultSalesOwner = owner
	if in.TaxFromFinance {
		if in.PricesIncludeTax == nil {
			return in, invalid("say whether your prices already include tax before turning tax on")
		}
		codes, err := r.TaxCodes(ctx)
		if err != nil {
			return in, err
		}
		if in.DefaultTaxCode != "" {
			tc, ok := findTaxCode(codes, in.DefaultTaxCode)
			if !ok {
				return in, invalid("%q is not a tax code Finance has for sales", in.DefaultTaxCode)
			}
			in.DefaultTaxCode = tc.Code
		}
	}
	in.FinanceFrom = strings.TrimSpace(in.FinanceFrom)
	if in.FinanceFrom != "" {
		if _, err := time.Parse(time.DateOnly, in.FinanceFrom); err != nil {
			return in, invalid("the start date must be a date (YYYY-MM-DD)")
		}
	}
	if in.SendToFinance && in.FinanceFrom == "" {
		return in, invalid("choose the date to start sending sales to Finance from")
	}
	accounts := map[string]string{}
	for method, account := range in.PaymentAccounts {
		m := lower(strings.ReplaceAll(method, " ", "_"))
		if a := strings.TrimSpace(account); m != "" && a != "" {
			accounts[m] = a
		}
	}
	in.PaymentAccounts = accounts
	at := now()
	in.UpdatedBy, in.UpdatedAt = "", nil
	if r.pool == nil {
		r.salesMem.mu.Lock()
		defer r.salesMem.mu.Unlock()
		in.UpdatedBy, in.UpdatedAt = actor, &at
		r.salesMem.settings = in
		return in, nil
	}
	doc, err := json.Marshal(in)
	if err != nil {
		return in, err
	}
	_, err = r.pool.Exec(ctx, `
		INSERT INTO dms_sales_settings (id, doc, updated_by, updated_at) VALUES (1, $1::jsonb, $2, $3)
		ON CONFLICT (id) DO UPDATE SET doc = EXCLUDED.doc, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		string(doc), actor, at)
	in.UpdatedBy, in.UpdatedAt = actor, &at
	return in, err
}
