package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iag/dms/backend/db"
	"github.com/iag/dms/backend/internal/config"
	"github.com/iag/dms/backend/internal/consumer"
	dmsdb "github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/migrate"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

func holdEvent(typ string, episode int, code, reason string) []byte {
	id := fmt.Sprintf("%s:ent-1:%s:%d", typ, code, episode)
	body := `"customerCode":"` + code + `","customerName":"Kampala Premium Beverages","entityId":"ent-1","reason":"` + reason + `"`
	if typ == store.CreditHoldType {
		body += `,"heldBy":"Finance","heldAt":"2026-12-22T08:00:00Z"`
	} else {
		body += `,"releasedBy":"Finance","releasedAt":"2026-12-22T09:00:00Z"`
	}
	return []byte(`{"id":"` + id + `","type":"` + typ + `","source":"iag.finance","data":{` + body + `}}`)
}

// Finance's credit-hold events refuse new orders for a held customer, and
// only while FINANCE_CREDIT_HOLD_ENABLED is on.
func TestCreditHoldRefusesNewOrdersLive(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := dmsdb.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	repo := store.New(pool)
	code := fmt.Sprintf("CUS-H%d", time.Now().UnixNano()%1_000_000)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM dms_orders WHERE outlet_id IN (SELECT id FROM dms_outlets WHERE name LIKE 'CH-test %')`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_outlets WHERE name LIKE 'CH-test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_distributors WHERE name LIKE 'CH-test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_finance_credit_holds WHERE customer_code = $1`, code)
	})

	dist, err := repo.CreateDistributor(models.DistributorInput{Name: "CH-test Dist", FinanceCustomerCode: code})
	if err != nil {
		t.Fatal(err)
	}
	out, err := repo.CreateOutlet(models.OutletInput{Name: "CH-test Shop", Channel: "Kiosk", DistributorID: dist.ID})
	if err != nil {
		t.Fatal(err)
	}
	unlinked, err := repo.CreateDistributor(models.DistributorInput{Name: "CH-test Unlinked"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.CreateOutlet(models.OutletInput{Name: "CH-test Other", Channel: "Kiosk", DistributorID: unlinked.ID})
	if err != nil {
		t.Fatal(err)
	}

	fin := consumer.NewFinance(consumer.FinanceConfig{Brokers: []string{"127.0.0.1:1"}, GroupID: "t", Topic: "t"}, repo)
	send := func(raw []byte) {
		t.Helper()
		if err := fin.Handle(ctx, raw); err != nil {
			t.Fatal(err)
		}
	}
	api := &API{Repo: repo, Cfg: config.Config{FinanceCreditHoldEnabled: true}}
	order := func(outletID string) (int, string) {
		dID := dist.ID
		if outletID == other.ID {
			dID = unlinked.ID
		}
		w := call(api.CreateOrder, http.MethodPost, "/v1/orders", "", `{"outletId":"`+outletID+`","distributorId":"`+dID+`","amountUgx":1000}`)
		return w.Code, w.Body.String()
	}

	if c, b := order(out.ID); c != http.StatusCreated {
		t.Fatalf("before any hold: %d %s", c, b)
	}

	// Hold: new order refused with Finance's reason in plain words.
	send(holdEvent(store.CreditHoldType, 1, code, "Invoices 60 days overdue"))
	c, b := order(out.ID)
	if c != http.StatusConflict || !strings.Contains(b, "Kampala Premium Beverages is on credit hold with Finance: Invoices 60 days overdue. Ask Finance to release it.") {
		t.Fatalf("held: %d %s", c, b)
	}
	// An outlet of a distributor with no Finance code is unaffected.
	if c, b := order(other.ID); c != http.StatusCreated {
		t.Fatalf("unlinked customer: %d %s", c, b)
	}
	// Status endpoints.
	w := call(api.GetOutletCreditHold, http.MethodGet, "/v1/outlets/x/credit-hold", out.ID, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"onHold":true`) {
		t.Fatalf("outlet status: %d %s", w.Code, w.Body.String())
	}
	h, _ := repo.CreditHoldFor(ctx, strings.ToLower(code))
	if !h.OnHold || h.Reason != "Invoices 60 days overdue" {
		t.Fatalf("hold row: %+v", h)
	}

	// Duplicate hold delivery changes nothing.
	changed, _ := repo.ApplyFinanceCreditEvent(ctx, fmt.Sprintf("%s:ent-1:%s:1", store.CreditHoldType, code), store.CreditHoldType, []byte(`{"customerCode":"`+code+`","reason":"other"}`))
	if changed {
		t.Fatal("duplicate hold reported a change")
	}
	if h, _ := repo.CreditHoldFor(ctx, code); h.Reason != "Invoices 60 days overdue" {
		t.Fatalf("duplicate overwrote: %+v", h)
	}

	// Release: orders allowed again; existing order untouched throughout.
	send(holdEvent(store.CreditReleasedType, 1, code, "Paid"))
	if c, b := order(out.ID); c != http.StatusCreated {
		t.Fatalf("after release: %d %s", c, b)
	}

	// Second cycle: hold 2, then a stale release 1 arrives late: still held.
	send(holdEvent(store.CreditHoldType, 2, code, "Overdue again"))
	send(holdEvent(store.CreditReleasedType, 1, code, "stale"))
	if c, _ := order(out.ID); c != http.StatusConflict {
		t.Fatalf("stale release lifted the hold: %d", c)
	}
	// Switch off: no refusal, hold state still recorded.
	off := &API{Repo: repo, Cfg: config.Config{FinanceCreditHoldEnabled: false}}
	w = call(off.CreateOrder, http.MethodPost, "/v1/orders", "", `{"outletId":"`+out.ID+`","distributorId":"`+dist.ID+`","amountUgx":1000}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("switch off: %d %s", w.Code, w.Body.String())
	}
	if h, _ := repo.CreditHoldFor(ctx, code); !h.OnHold {
		t.Fatal("hold not recorded with switch off")
	}

	// Out of order the other way: release 3 before hold 3 leaves it released.
	send(holdEvent(store.CreditReleasedType, 3, code, "Paid"))
	send(holdEvent(store.CreditHoldType, 3, code, "late hold"))
	if c, b := order(out.ID); c != http.StatusCreated {
		t.Fatalf("late hold after release: %d %s", c, b)
	}
}

// End to end with the credit check on: an over-limit customer's draft is saved
// with a warning, submitting it asks Finance with the order's own SO- number,
// an override on that number lets it through, another order is refused, a
// dunning hold refuses at create, and an unreachable Finance refuses at submit.
func TestCreditLimitHoldChecksAtSubmitLive(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := dmsdb.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	repo := store.New(pool)
	code := fmt.Sprintf("CUS-L%d", time.Now().UnixNano()%1_000_000)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM dms_orders WHERE outlet_id IN (SELECT id FROM dms_outlets WHERE name LIKE 'CL-test %')`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_outlets WHERE name LIKE 'CL-test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_distributors WHERE name LIKE 'CL-test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_finance_credit_holds WHERE customer_code = $1`, code)
	})
	dist, err := repo.CreateDistributor(models.DistributorInput{Name: "CL-test Dist", FinanceCustomerCode: code})
	if err != nil {
		t.Fatal(err)
	}
	out, err := repo.CreateOutlet(models.OutletInput{Name: "CL-test Shop", Channel: "Kiosk", DistributorID: dist.ID})
	if err != nil {
		t.Fatal(err)
	}
	fin := consumer.NewFinance(consumer.FinanceConfig{Brokers: []string{"127.0.0.1:1"}, GroupID: "t", Topic: "t"}, repo)
	send := func(typ string, ep int, source string) {
		t.Helper()
		raw := fmt.Sprintf(`{"id":"%s:ent-1:%s:%d","type":"%s","source":"iag.finance","data":{"customerCode":"%s","customerName":"Kampala Premium Beverages","entityId":"ent-1","reason":"x","source":"%s"}}`, typ, code, ep, typ, code, source)
		if err := fin.Handle(ctx, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}

	var allowedRef atomic.Value
	allowedRef.Store("")
	var asked atomic.Value
	asked.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		ref, _ := b["orderRef"].(string)
		asked.Store(ref + "|" + fmt.Sprint(b["amount"]))
		_, _ = w.Write([]byte(fmt.Sprintf(`{"enabled":true,"allowed":%t}`, ref != "" && ref == allowedRef.Load().(string))))
	}))
	defer srv.Close()
	api := &API{Repo: repo, Finance: financeclient.New(financeclient.Config{BaseURL: srv.URL}),
		Cfg: config.Config{FinanceCreditHoldEnabled: true, FinanceCreditCheckEnabled: true}}
	create := func(a *API) (int, string) {
		w := call(a.CreateOrder, http.MethodPost, "/v1/orders", "", `{"outletId":"`+out.ID+`","distributorId":"`+dist.ID+`","amountUgx":450000}`)
		return w.Code, w.Body.String()
	}
	submit := func(a *API, id string) (int, string) {
		w := call(a.PatchOrderStatus, http.MethodPatch, "/v1/orders/x/status", id, `{"status":"submitted"}`)
		return w.Code, w.Body.String()
	}
	idOf := func(body string) string {
		var o models.Order
		if err := json.Unmarshal([]byte(body), &o); err != nil || o.ID == "" {
			t.Fatalf("order body %s: %v", body, err)
		}
		return o.ID
	}

	send(store.CreditHoldType, 1, "credit_limit")
	c, b := create(api)
	if c != http.StatusCreated || !strings.Contains(b, `"creditWarning":"Kampala Premium Beverages is over its credit limit`) {
		t.Fatalf("create over limit: %d %s", c, b)
	}
	first := idOf(b)
	_, b2 := create(api)
	second := idOf(b2)

	// Finance has allowed only the first order's number.
	allowedRef.Store(first)
	if c, b := submit(api, second); c != http.StatusConflict || !strings.Contains(b, "over its credit limit; ask Finance for a credit override") {
		t.Fatalf("submit without override: %d %s", c, b)
	}
	if got := asked.Load().(string); got != second+"|450000" {
		t.Fatalf("Finance was asked %q", got)
	}
	if c, b := submit(api, first); c != http.StatusOK || !strings.Contains(b, `"status":"submitted"`) {
		t.Fatalf("submit with override: %d %s", c, b)
	}
	if o, _ := repo.GetOrder(second); o.Status != "draft" {
		t.Fatalf("refused order moved: %s", o.Status)
	}

	// Finance unreachable: 503, order stays a draft.
	down := &API{Repo: repo, Finance: financeclient.New(financeclient.Config{BaseURL: "http://127.0.0.1:1"}), Cfg: api.Cfg}
	if c, b := submit(down, second); c != http.StatusServiceUnavailable || !strings.Contains(b, "couldn't be done") {
		t.Fatalf("unreachable: %d %s", c, b)
	}

	// Check off: refused at create exactly as before.
	off := &API{Repo: repo, Finance: api.Finance, Cfg: config.Config{FinanceCreditHoldEnabled: true}}
	if c, b := create(off); c != http.StatusConflict || !strings.Contains(b, "over its credit limit") {
		t.Fatalf("check off: %d %s", c, b)
	}

	// A dunning hold as well: refused at create, and blocked at submit.
	send(store.CreditHoldType, 2, "dunning")
	if c, _ := create(api); c != http.StatusConflict {
		t.Fatalf("dunning at create: %d", c)
	}
	if c, _ := submit(api, second); c != http.StatusConflict {
		t.Fatalf("dunning at submit: %d", c)
	}
}
