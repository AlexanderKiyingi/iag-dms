package financeclient

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

// taxCacheFor is how long an answer is reused. Finance's codes change a few
// times a year; five minutes keeps invoicing quick without a stale day.
const taxCacheFor = 5 * time.Minute

// Tax reads Finance's tax codes and each product's code (store.TaxSource).
type Tax struct {
	client *Client
	now    func() time.Time

	mu       sync.Mutex
	codes    []models.TaxCode
	codesAt  time.Time
	products map[string]productTax
}

type productTax struct {
	code string
	at   time.Time
}

func NewTax(c *Client) *Tax {
	return &Tax{client: c, now: time.Now, products: map[string]productTax{}}
}

// TaxCodes lists the active codes a sale can use: not a reverse-charge code
// (that is the buyer's own VAT) and not a group of several taxes, which an
// invoice line here cannot hold.
func (t *Tax) TaxCodes(ctx context.Context) ([]models.TaxCode, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.codes != nil && t.now().Sub(t.codesAt) < taxCacheFor {
		return t.codes, nil
	}
	if !t.client.Enabled() {
		return nil, store.ErrTaxUnavailable
	}
	var out struct {
		TaxCodes []struct {
			Code          string `json:"code"`
			Name          string `json:"name"`
			Rate          string `json:"rate"`
			Active        bool   `json:"active"`
			ReverseCharge bool   `json:"reverseCharge"`
			IsGroup       bool   `json:"isGroup"`
		} `json:"taxCodes"`
	}
	if err := t.client.getJSON(ctx, "/v1/tax-codes", &out); err != nil {
		slog.WarnContext(ctx, "dms: finance tax codes unavailable", "err", err)
		return nil, store.ErrTaxUnavailable
	}
	codes := []models.TaxCode{}
	for _, c := range out.TaxCodes {
		rate, err := strconv.ParseFloat(strings.TrimSpace(c.Rate), 64)
		if err != nil || !c.Active || c.ReverseCharge || c.IsGroup {
			continue
		}
		// Finance keeps a fraction (0.18). Four decimals of a percent, so 18 is 18.
		pct, _ := strconv.ParseFloat(fmt.Sprintf("%.4f", rate*100), 64)
		codes = append(codes, models.TaxCode{Code: c.Code, Name: c.Name, RatePct: pct})
	}
	t.codes, t.codesAt = codes, t.now()
	return codes, nil
}

// ProductTaxCodes maps each product (lower case) to its tax code in Finance.
func (t *Tax) ProductTaxCodes(ctx context.Context, products []string) (map[string]string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]string{}
	var ask []string
	seen := map[string]bool{}
	for _, p := range products {
		key := strings.ToLower(strings.TrimSpace(p))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if known, ok := t.products[key]; ok && t.now().Sub(known.at) < taxCacheFor {
			if known.code != "" {
				out[key] = known.code
			}
			continue
		}
		ask = append(ask, key)
	}
	const batch = 50
	for len(ask) > 0 {
		n := min(batch, len(ask))
		q := url.Values{"codes": ask[:n], "limit": {strconv.Itoa(batch)}}
		var page struct {
			Items []struct {
				Code    string `json:"code"`
				TaxCode string `json:"tax_code"`
			} `json:"items"`
		}
		if !t.client.Enabled() {
			return nil, store.ErrTaxUnavailable
		}
		if err := t.client.getJSON(ctx, "/v1/stock-items?"+q.Encode(), &page); err != nil {
			slog.WarnContext(ctx, "dms: finance product tax codes unavailable", "err", err)
			return nil, store.ErrTaxUnavailable
		}
		at := t.now()
		for _, key := range ask[:n] {
			t.products[key] = productTax{at: at}
		}
		for _, it := range page.Items {
			key, code := strings.ToLower(strings.TrimSpace(it.Code)), strings.TrimSpace(it.TaxCode)
			t.products[key] = productTax{code: code, at: at}
			if code != "" && seen[key] {
				out[key] = code
			}
		}
		ask = ask[n:]
	}
	return out, nil
}

// UnbookedSale is a sale Finance received and could not fully book.
type UnbookedSale struct {
	InvoiceRef string `json:"invoiceRef"`
	Status     string `json:"status"`
	Attention  string `json:"attention"`
}

// UnbookedSales lists them, with Finance's reason.
func (c *Client) UnbookedSales(ctx context.Context) ([]UnbookedSale, error) {
	var out struct {
		Items []UnbookedSale `json:"items"`
	}
	err := c.getJSON(ctx, "/v1/ar/distribution-sales?status=attention&limit=200", &out)
	return out.Items, err
}

// ReceivingAccount is a Finance bank or cash account money can be paid into.
type ReceivingAccount struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// ReceivingAccounts lists them: codes and names only.
func (c *Client) ReceivingAccounts(ctx context.Context) ([]ReceivingAccount, error) {
	var out struct {
		Items []ReceivingAccount `json:"items"`
	}
	err := c.getJSON(ctx, "/v1/ar/receiving-accounts", &out)
	return out.Items, err
}
