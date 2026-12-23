package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/internal/config"
	"github.com/iag/dms/backend/internal/ctxkeys"
	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/platformauth"
	"github.com/iag/dms/backend/internal/store"
)

// financeStub answers Finance's credit-check with the given body and counts calls.
func financeStub(t *testing.T, status int, body string, calls *int32, got *map[string]any) *financeclient.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/ar/customers/CUS-1/credit-check" {
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
		}
		if got != nil {
			_ = json.NewDecoder(r.Body).Decode(got)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return financeclient.New(financeclient.Config{BaseURL: srv.URL})
}

func holdWith(sources ...string) store.CreditHold {
	return store.CreditHold{CustomerCode: "CUS-1", CustomerName: "Kampala Premium Beverages", OnHold: true, Sources: sources, Reason: "Invoices 60 days overdue"}
}

func decide(h *API, hold store.CreditHold) (refused bool, code int, body string) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/orders", nil)
	c.Set(ctxkeys.Claims, &platformauth.Claims{Email: "rep@iag.test"})
	refused = h.refuseForHold(c, hold, creditOrder{Amount: 450000, Currency: "UGX", Ref: "SO-9", RaisedBy: actorEmail(c)})
	return refused, w.Code, w.Body.String()
}

func TestCreditLimitHold_OverrideAllows(t *testing.T) {
	var calls int32
	var got map[string]any
	h := &API{Cfg: config.Config{FinanceCreditCheckEnabled: true}, Finance: financeStub(t, 200, `{"enabled":true,"allowed":true,"overLimit":true,"overridden":true}`, &calls, &got)}
	if refused, _, _ := decide(h, holdWith(store.CreditSourceCreditLimit)); refused {
		t.Fatal("order refused although Finance allowed it")
	}
	if got["amount"] != "450000" || got["currency"] != "UGX" || got["source"] != "dms" || got["orderRef"] != "SO-9" || got["raisedBy"] != "rep@iag.test" {
		t.Fatalf("credit-check body = %v", got)
	}
}

func TestCreditLimitHold_FinanceRefuses(t *testing.T) {
	var calls int32
	h := &API{Cfg: config.Config{FinanceCreditCheckEnabled: true}, Finance: financeStub(t, 200, `{"enabled":true,"allowed":false,"overLimit":true}`, &calls, nil)}
	refused, code, body := decide(h, holdWith(store.CreditSourceCreditLimit))
	if !refused || code != http.StatusConflict || !strings.Contains(body, "is over its credit limit; ask Finance for a credit override for this order.") {
		t.Fatalf("refused=%v code=%d body=%s", refused, code, body)
	}
}

func TestCreditLimitHold_FinanceUnreachableFailsClosed(t *testing.T) {
	var calls int32
	for name, c := range map[string]*financeclient.Client{
		"500":  financeStub(t, 500, `boom`, &calls, nil),
		"down": financeclient.New(financeclient.Config{BaseURL: "http://127.0.0.1:1"}),
	} {
		h := &API{Cfg: config.Config{FinanceCreditCheckEnabled: true}, Finance: c}
		refused, code, body := decide(h, holdWith(store.CreditSourceCreditLimit))
		if !refused || code != http.StatusServiceUnavailable || !strings.Contains(body, "credit check for Kampala Premium Beverages couldn't be done") || !strings.Contains(body, "try again") {
			t.Fatalf("%s: refused=%v code=%d body=%s", name, refused, code, body)
		}
	}
}

func TestDunningHoldStillBlocks(t *testing.T) {
	var calls int32
	h := &API{Cfg: config.Config{FinanceCreditCheckEnabled: true}, Finance: financeStub(t, 200, `{"allowed":true}`, &calls, nil)}
	for _, sources := range [][]string{{store.CreditSourceDunning}, {store.CreditSourceCreditLimit, store.CreditSourceDunning}, nil} {
		refused, code, _ := decide(h, holdWith(sources...))
		if !refused || code != http.StatusConflict {
			t.Fatalf("sources %v: refused=%v code=%d", sources, refused, code)
		}
	}
	if calls != 0 {
		t.Fatalf("Finance asked %d times for a dunning hold", calls)
	}
}

func TestCreditLimitHold_SwitchOffKeepsToday(t *testing.T) {
	var calls int32
	fin := financeStub(t, 200, `{"allowed":true}`, &calls, nil)
	for name, h := range map[string]*API{
		"switch off":  {Cfg: config.Config{}, Finance: fin},
		"no finance":  {Cfg: config.Config{FinanceCreditCheckEnabled: true}, Finance: financeclient.New(financeclient.Config{})},
		"nil finance": {Cfg: config.Config{FinanceCreditCheckEnabled: true}},
	} {
		refused, code, body := decide(h, holdWith(store.CreditSourceCreditLimit))
		if !refused || code != http.StatusConflict || !strings.Contains(body, "ask Finance for a credit override") {
			t.Fatalf("%s: refused=%v code=%d body=%s", name, refused, code, body)
		}
	}
	if calls != 0 {
		t.Fatalf("Finance asked %d times with the check off", calls)
	}
}

func decideCreate(h *API, hold store.CreditHold) (warning string, refused bool, code int, body string) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/orders", nil)
	warning, refused = h.createDecision(c, hold)
	return warning, refused, w.Code, w.Body.String()
}

// At create, a credit-limit-only hold saves the draft with a warning (check on);
// dunning refuses; with the check off it refuses as before.
func TestCreateOrder_CreditLimitHoldWarnsDunningRefuses(t *testing.T) {
	var calls int32
	on := &API{Cfg: config.Config{FinanceCreditCheckEnabled: true}, Finance: financeStub(t, 200, `{"allowed":false}`, &calls, nil)}
	warn, refused, _, _ := decideCreate(on, holdWith(store.CreditSourceCreditLimit))
	if refused || !strings.Contains(warn, "over its credit limit") || !strings.Contains(warn, "when it is submitted") {
		t.Fatalf("warn=%q refused=%v", warn, refused)
	}
	for _, src := range [][]string{{store.CreditSourceDunning}, {store.CreditSourceCreditLimit, store.CreditSourceDunning}} {
		if _, refused, code, _ := decideCreate(on, holdWith(src...)); !refused || code != http.StatusConflict {
			t.Fatalf("%v: refused=%v code=%d", src, refused, code)
		}
	}
	off := &API{Cfg: config.Config{}, Finance: financeStub(t, 200, `{"allowed":true}`, &calls, nil)}
	if _, refused, code, body := decideCreate(off, holdWith(store.CreditSourceCreditLimit)); !refused || code != http.StatusConflict || !strings.Contains(body, "ask Finance for a credit override") {
		t.Fatalf("switch off: refused=%v code=%d body=%s", refused, code, body)
	}
	if calls != 0 {
		t.Fatalf("Finance asked %d times at create", calls)
	}
}

// Confirmation with the check off changes nothing (no hold lookup, no call).
func TestConfirm_SwitchOffUnchanged(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPatch, "/v1/orders/SO-9/status", nil)
	h := &API{Cfg: config.Config{FinanceCreditHoldEnabled: true}}
	if h.refuseAtConfirm(c, models.Order{ID: "SO-9", OutletID: "o", AmountUGX: 5}) {
		t.Fatal("confirmation refused with the check off")
	}
}
