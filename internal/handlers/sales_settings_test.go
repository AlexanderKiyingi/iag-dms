package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iag/dms/backend/internal/events"
	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

type memOutbox struct {
	sales []models.FinanceSaleState
	fail  bool
}

func (m *memOutbox) Enqueue(_ context.Context, eventType, key string, payload any) error {
	if eventType != FinanceSaleChanged {
		return nil
	}
	if m.fail {
		return errors.New("no room")
	}
	var s models.FinanceSaleState
	if err := json.Unmarshal(payload.(events.Envelope).Data, &s); err != nil {
		return err
	}
	if key != s.ID {
		return errors.New("messages for one sale must share its key")
	}
	m.sales = append(m.sales, s)
	return nil
}

func salesDesk(t *testing.T) (*API, *memOutbox) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tax-codes":
			_, _ = w.Write([]byte(`{"taxCodes":[{"code":"STD18","name":"Standard","rate":"0.18","active":true}]}`))
		case "/v1/stock-items":
			_, _ = w.Write([]byte(`{"items":[{"code":"SKU-1","tax_code":"STD18"}]}`))
		case "/v1/ar/receiving-accounts":
			_, _ = w.Write([]byte(`{"items":[{"code":"MOMO","name":"Mobile money"}]}`))
		case "/v1/ar/distribution-sales":
			_, _ = w.Write([]byte(`{"items":[{"invoiceRef":"SINV-00001","status":"attention","attention":"Finance has no customer X."}]}`))
		default:
			t.Errorf("finance path %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	fin := financeclient.New(financeclient.Config{BaseURL: srv.URL})
	repo := store.NewMemoryWith(store.Fixture{
		Distributors: []models.Distributor{{ID: "D-001", Name: "Kampala", FinanceCustomerCode: "CUS-1"}},
		Outlets:      []models.Outlet{{ID: "OUT-1", Name: "Kiosk", DistributorID: "D-001", Status: "active"}},
	})
	repo.SetTaxSource(financeclient.NewTax(fin))
	bus := events.New(events.Config{Enabled: true, Brokers: []string{"127.0.0.1:1"}})
	box := &memOutbox{}
	bus.SetOutbox(box)
	return &API{Repo: repo, Finance: fin, Events: bus}, box
}

const allOn = `{"taxFromFinance":true,"pricesIncludeTax":true,"sendToFinance":true,"financeFrom":"2026-12-01","defaultSalesOwner":"own","paymentAccounts":{"cash":"MOMO"}}`

func TestSalesSettingsNeedTheEventBus(t *testing.T) {
	api, _ := salesDesk(t)
	api.Events = nil
	if w := call(api.PutSalesSettings, http.MethodPut, "/v1/sales-settings", "", allOn); w.Code != http.StatusConflict {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w := call(api.GetSalesSettings, http.MethodGet, "/v1/sales-settings", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sendToFinance":false`) || !strings.Contains(w.Body.String(), `"ratePct":18`) || !strings.Contains(w.Body.String(), `"eventsOn":false`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestSaleReachesFinanceThroughTheAPI(t *testing.T) {
	api, box := salesDesk(t)
	if w := call(api.PutSalesSettings, http.MethodPut, "/v1/sales-settings", "", allOn); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Finance has no customer X.") || !strings.Contains(w.Body.String(), "MOMO") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	do := func(h func() *httptest.ResponseRecorder, want int) map[string]any {
		t.Helper()
		w := h()
		if w.Code != want {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	seen := do(func() *httptest.ResponseRecorder {
		return call(api.PreviewInvoiceTax, http.MethodPost, "/v1/secondary-invoices/tax-preview", "", `{"lines":[{"itemId":"SKU-1","quantity":1,"unitPriceUgx":11800}]}`)
	}, http.StatusOK)
	if seen["taxed"] != true || seen["taxUgx"].(float64) != 1800 || seen["netUgx"].(float64) != 10000 {
		t.Fatalf("%v", seen)
	}
	inv := do(func() *httptest.ResponseRecorder {
		return call(api.CreateSecondaryInvoice, http.MethodPost, "/v1/secondary-invoices", "",
			`{"date":"2026-12-27","outletId":"OUT-1","paymentTerms":"Cash on delivery","status":"invoiced","taxUgx":5,"lines":[{"itemId":"SKU-1","quantity":1,"unitPriceUgx":11800}]}`)
	}, http.StatusCreated)
	id := inv["id"].(string)
	if inv["taxUgx"].(float64) != 1800 || len(box.sales) != 1 || box.sales[0].Total != 11800 {
		t.Fatalf("%v %+v", inv, box.sales)
	}
	got := do(func() *httptest.ResponseRecorder {
		return call(api.GetSecondaryInvoice, http.MethodGet, "/v1/secondary-invoices/"+id, id, "")
	}, http.StatusOK)
	if got["finance"].(map[string]any)["status"] != "sent" {
		t.Fatalf("%v", got)
	}
	// The message could not be stored: the payment still saves, and goes later.
	box.fail = true
	do(func() *httptest.ResponseRecorder {
		return call(api.CreateCollection, http.MethodPost, "/v1/collections", "", `{"date":"2026-12-27","invoiceId":"`+id+`","amountUgx":800,"method":"cash"}`)
	}, http.StatusCreated)
	box.fail = false
	if n, err := api.Repo.SyncFinanceSales(context.Background(), api.SendFinanceSale); err != nil || n != 1 || len(box.sales[1].Payments) != 1 {
		t.Fatalf("%d %v %+v", n, err, box.sales)
	}
	ret := do(func() *httptest.ResponseRecorder {
		return call(api.CreateOutletReturn, http.MethodPost, "/v1/outlet-returns", "", `{"date":"2026-12-27","invoiceId":"`+id+`","itemId":"SKU-1","quantity":0.5,"reason":"expired","status":"credited"}`)
	}, http.StatusCreated)
	if last := box.sales[len(box.sales)-1]; len(last.Credits) != 1 || last.Credits[0].ID != ret["id"] || last.Credits[0].Tax != 900 {
		t.Fatalf("%+v", last)
	}
}
