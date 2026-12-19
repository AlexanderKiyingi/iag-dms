package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

// fakeFinance serves Finance's GET /v1/customers; down makes it fail.
func fakeFinance(t *testing.T, down *bool) *financeclient.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/customers" {
			t.Errorf("finance path = %s", r.URL.Path)
		}
		if down != nil && *down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"items":[
			{"id":"c1","code":"CUS-0001","name":"Kampala Premium Beverages","currency":"UGX","active":true},
			{"id":"c2","code":"CUS-0002","name":"Mbarara Traders","currency":"UGX","active":true}]}`))
	}))
	t.Cleanup(srv.Close)
	return financeclient.New(financeclient.Config{BaseURL: srv.URL})
}

func call(handler gin.HandlerFunc, method, path, id, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	handler(c)
	return w
}

func TestDistributorLinksToAFinanceCustomer(t *testing.T) {
	down := false
	repo := store.NewMemoryWith(store.Fixture{Distributors: []models.Distributor{
		{ID: "D-001", Name: "Kampala Premium", Status: "active"},
		{ID: "D-002", Name: "Mbarara", Status: "active"},
	}})
	api := &API{Repo: repo, Finance: fakeFinance(t, &down)}

	// Finance's spelling is stored, whatever case was typed.
	w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-001", "D-001", `{"financeCustomerCode":" cus-0001 "}`)
	if w.Code != http.StatusOK {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}
	var d models.Distributor
	_ = json.Unmarshal(w.Body.Bytes(), &d)
	if d.FinanceCustomerCode != "CUS-0001" || d.Name != "Kampala Premium" {
		t.Fatalf("linked distributor = %+v", d)
	}

	// One distributor per Finance customer.
	if w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-002", "D-002", `{"financeCustomerCode":"CUS-0001"}`); w.Code != http.StatusConflict {
		t.Fatalf("second distributor on the same customer: %d %s", w.Code, w.Body.String())
	}
	// A code Finance does not have.
	if w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-002", "D-002", `{"financeCustomerCode":"CUS-9999"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown code: %d %s", w.Code, w.Body.String())
	}
	// Finance down: refused, never stored unchecked.
	down = true
	if w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-002", "D-002", `{"financeCustomerCode":"CUS-0002"}`); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("finance down: %d %s", w.Code, w.Body.String())
	}
	if got, _ := repo.GetDistributor("D-002"); got.FinanceCustomerCode != "" {
		t.Fatalf("stored while finance was down: %+v", got)
	}
	// Clearing needs no check, even with Finance down.
	if w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-001", "D-001", `{"financeCustomerCode":""}`); w.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", w.Code, w.Body.String())
	}
	// Other fields still edit.
	if w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-002", "D-002", `{"region":"West"}`); w.Code != http.StatusOK {
		t.Fatalf("region: %d %s", w.Code, w.Body.String())
	}
	if w := call(api.PatchDistributor, http.MethodPatch, "/v1/distributors/D-404", "D-404", `{"region":"West"}`); w.Code != http.StatusNotFound {
		t.Fatalf("missing distributor: %d", w.Code)
	}
}

func TestOutletFinanceCustomerIsOptionalAndChecked(t *testing.T) {
	repo := store.NewMemoryWith(store.Fixture{Distributors: []models.Distributor{{ID: "D-001", Name: "Kampala Premium"}}})
	api := &API{Repo: repo, Finance: fakeFinance(t, nil)}

	// An ordinary shop has no Finance customer.
	w := call(api.CreateOutlet, http.MethodPost, "/v1/outlets", "", `{"name":"Shop","channel":"Bar","distributorId":"D-001"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("plain outlet: %d %s", w.Code, w.Body.String())
	}
	var plain models.Outlet
	_ = json.Unmarshal(w.Body.Bytes(), &plain)
	if plain.FinanceCustomerCode != "" {
		t.Fatalf("plain outlet got a code: %+v", plain)
	}

	// A directly invoiced shop names its Finance customer; outlets may share one.
	for i := 0; i < 2; i++ {
		w = call(api.CreateOutlet, http.MethodPost, "/v1/outlets", "", `{"name":"Chain shop","channel":"Supermarket","distributorId":"D-001","financeCustomerCode":"cus-0002"}`)
		if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"financeCustomerCode":"CUS-0002"`) {
			t.Fatalf("billed outlet %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if w = call(api.CreateOutlet, http.MethodPost, "/v1/outlets", "", `{"name":"X","channel":"Bar","distributorId":"D-001","financeCustomerCode":"NOPE"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown code on create: %d %s", w.Code, w.Body.String())
	}

	// PATCH sets and clears it; leaving it out keeps it.
	w = patchOutlet(api, plain.ID, `{"financeCustomerCode":"CUS-0001"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"financeCustomerCode":"CUS-0001"`) {
		t.Fatalf("set on patch: %d %s", w.Code, w.Body.String())
	}
	w = patchOutlet(api, plain.ID, `{"phone":"0700000000"}`)
	if !strings.Contains(w.Body.String(), `"financeCustomerCode":"CUS-0001"`) {
		t.Fatalf("an unrelated patch dropped the code: %s", w.Body.String())
	}
	// Resending the same link (as a form does) needs no Finance check.
	api.Finance = financeclient.New(financeclient.Config{})
	w = patchOutlet(api, plain.ID, `{"financeCustomerCode":"cus-0001","phone":"0711"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"financeCustomerCode":"CUS-0001"`) {
		t.Fatalf("unchanged link with finance off: %d %s", w.Code, w.Body.String())
	}
	w = patchOutlet(api, plain.ID, `{"financeCustomerCode":""}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"financeCustomerCode":""`) {
		t.Fatalf("clear on patch: %d %s", w.Code, w.Body.String())
	}
}

func TestFinanceCodesNeedAConnectedFinance(t *testing.T) {
	repo := store.NewMemoryWith(store.Fixture{Distributors: []models.Distributor{{ID: "D-001", Name: "Kampala Premium"}}})
	api := &API{Repo: repo, Finance: financeclient.New(financeclient.Config{})}
	if w := call(api.CreateOutlet, http.MethodPost, "/v1/outlets", "", `{"name":"X","channel":"Bar","distributorId":"D-001","financeCustomerCode":"CUS-0001"}`); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("code without finance: %d %s", w.Code, w.Body.String())
	}
	if w := call(api.CreateOutlet, http.MethodPost, "/v1/outlets", "", `{"name":"X","channel":"Bar","distributorId":"D-001"}`); w.Code != http.StatusCreated {
		t.Fatalf("no code without finance: %d %s", w.Code, w.Body.String())
	}
	w := call(api.ListFinanceCustomers, http.MethodGet, "/v1/finance/customers", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"connected":false`) {
		t.Fatalf("list without finance: %d %s", w.Code, w.Body.String())
	}
}

func TestListFinanceCustomers(t *testing.T) {
	down := false
	api := &API{Repo: store.NewMemoryWith(store.Fixture{}), Finance: fakeFinance(t, &down)}
	w := call(api.ListFinanceCustomers, http.MethodGet, "/v1/finance/customers", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"CUS-0002"`) || !strings.Contains(w.Body.String(), `"connected":true`) {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	down = true
	if w := call(api.ListFinanceCustomers, http.MethodGet, "/v1/finance/customers", "", ""); w.Code != http.StatusBadGateway {
		t.Fatalf("finance down: %d", w.Code)
	}
}
