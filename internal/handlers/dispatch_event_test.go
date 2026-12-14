package handlers

import (
	"reflect"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

func TestDispatchCreatedPayloadCarriesOrders(t *testing.T) {
	p := dispatchCreatedPayload(models.Dispatch{ID: "DSP-1", TruckID: "UBA-1", Driver: "Okello", OrderIDs: []string{"ORD-1", "ORD-2"}})
	if p["dispatch_id"] != "DSP-1" || p["id"] != "DSP-1" || p["truckId"] != "UBA-1" {
		t.Fatalf("ids: %v", p)
	}
	if !reflect.DeepEqual(p["order_refs"], []string{"ORD-1", "ORD-2"}) {
		t.Fatalf("order_refs: %v", p["order_refs"])
	}
	if got := dispatchCreatedPayload(models.Dispatch{ID: "DSP-2"})["order_refs"]; !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("empty order_refs should be [], got %#v", got)
	}
}
