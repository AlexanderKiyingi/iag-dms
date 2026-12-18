package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

func vanCall(api *API, method, target, id, body string, h func(*API, *gin.Context)) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	h(api, c)
	return w
}

func TestVanLoadFleetTripRefOverHTTP(t *testing.T) {
	repo := store.NewMemoryWith(store.Fixture{})
	api := &API{Repo: repo}
	l, err := repo.CreateVanLoad(models.VanLoad{VehicleID: "UBK 1", Quantity: 4, FleetTripRef: "trip-1"})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := repo.CreateVanLoad(models.VanLoad{VehicleID: "UBK 2", Quantity: 4})

	list := func(q string) []models.VanLoad {
		t.Helper()
		w := vanCall(api, http.MethodGet, "/v1/van-loads"+q, "", "", (*API).ListVanLoads)
		var out struct{ Items []models.VanLoad }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Items
	}
	if got := list("?fleet_trip_ref=trip-1"); len(got) != 1 || got[0].ID != l.ID || got[0].FleetTripRef != "trip-1" {
		t.Fatalf("filter: %+v", got)
	}
	if got := list(""); len(got) != 2 {
		t.Fatalf("unfiltered: %d rows", len(got))
	}

	patch := func(id, body string) models.VanLoad {
		t.Helper()
		w := vanCall(api, http.MethodPatch, "/v1/van-loads/"+id, id, body, (*API).UpdateVanLoad)
		if w.Code != http.StatusOK {
			t.Fatalf("patch %s: %d %s", body, w.Code, w.Body.String())
		}
		var v models.VanLoad
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}
	if v := patch(l.ID, `{"vehicleId":"UBK 1","quantity":4,"notes":"x"}`); v.FleetTripRef != "trip-1" {
		t.Fatalf("edit without ref dropped it: %q", v.FleetTripRef)
	}
	if v := patch(other.ID, `{"vehicleId":"UBK 2","quantity":4,"fleetTripRef":"trip-2"}`); v.FleetTripRef != "trip-2" {
		t.Fatalf("set: %q", v.FleetTripRef)
	}
	if v := patch(l.ID, `{"vehicleId":"UBK 1","quantity":4,"fleetTripRef":""}`); v.FleetTripRef != "" {
		t.Fatalf("clear: %q", v.FleetTripRef)
	}
	if got := list("?fleet_trip_ref=trip-1"); len(got) != 0 {
		t.Fatalf("cleared ref still listed: %+v", got)
	}
	w := vanCall(api, http.MethodPatch, "/v1/van-loads/"+l.ID, l.ID, `{"vehicleId":"UBK 1","quantity":4,"fleetTripRef":"`+strings.Repeat("x", 65)+`"}`, (*API).UpdateVanLoad)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("65-char ref: %d", w.Code)
	}
}
