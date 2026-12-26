package financeclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iag/dms/backend/internal/store"
)

func TestTaxFromFinance(t *testing.T) {
	calls, down := map[string]int{}, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[r.URL.Path]++
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/v1/tax-codes":
			_, _ = w.Write([]byte(`{"taxCodes":[
				{"code":"STD18","name":"Standard","rate":"0.18","active":true},
				{"code":"EXEMPT","name":"Exempt","rate":"0","active":true},
				{"code":"OLD","rate":"0.17","active":false},
				{"code":"RC","rate":"0.18","active":true,"reverseCharge":true},
				{"code":"GRP","rate":"0.3","active":true,"isGroup":true}]}`))
		case "/v1/stock-items":
			if got := strings.Join(r.URL.Query()["codes"], ","); got != "sku-1,sku-9" {
				t.Errorf("asked for %q", got)
			}
			_, _ = w.Write([]byte(`{"items":[{"code":"SKU-1","tax_code":"STD18"}]}`))
		}
	}))
	defer srv.Close()
	at := time.Now()
	tax := NewTax(New(Config{BaseURL: srv.URL}))
	tax.now = func() time.Time { return at }
	ctx := context.Background()

	codes, err := tax.TaxCodes(ctx)
	if err != nil || len(codes) != 2 || codes[0].Code != "STD18" || codes[0].RatePct != 18 {
		t.Fatalf("%+v %v", codes, err)
	}
	for range 2 {
		got, err := tax.ProductTaxCodes(ctx, []string{" SKU-1", "sku-9", "sku-1"})
		if err != nil || len(got) != 1 || got["sku-1"] != "STD18" {
			t.Fatalf("%v %v", got, err)
		}
	}
	down = true
	if _, err := tax.TaxCodes(ctx); err != nil || calls["/v1/tax-codes"] != 1 || calls["/v1/stock-items"] != 1 {
		t.Fatalf("answers should be reused: %v %v", calls, err)
	}
	at = at.Add(6 * time.Minute)
	if _, err := tax.TaxCodes(ctx); !errors.Is(err, store.ErrTaxUnavailable) {
		t.Fatalf("a stale rate must not be used once finance can't be asked: %v", err)
	}
}
