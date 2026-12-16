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

func beatAPI(t *testing.T) *API {
	t.Helper()
	return &API{Repo: store.NewMemoryWith(store.Fixture{
		Distributors: []models.Distributor{{ID: "D-001", Name: "Kampala Premium"}},
		Beats:        []models.Beat{{ID: "BT-01", Name: "Nakawa", RepID: "FF-01", Status: "active"}},
		Reps:         []models.FieldRep{{ID: "FF-01", Name: "Aisha", BeatID: "BT-01"}, {ID: "FF-02", Name: "Okello"}},
	})}
}

func beatCall(api *API, method, id, body string, h func(*gin.Context)) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, "/v1/beats/"+id, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	h(c)
	// gin writes a body-less status (204) when the request ends; flush it here.
	c.Writer.WriteHeaderNow()
	return w
}

func TestCreateBeatCopiesRepNameAndValidates(t *testing.T) {
	api := beatAPI(t)
	w := beatCall(api, http.MethodPost, "", `{"name":" Ntinda Thursday ","repId":"FF-02","distanceKm":"11.257"}`, api.CreateBeat)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var b models.Beat
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if b.ID == "" || b.Name != "Ntinda Thursday" || b.RepName != "Okello" || b.Status != "planned" || b.DistanceKm != 11.26 {
		t.Fatalf("unexpected beat: %+v", b)
	}
	for _, body := range []string{`{}`, `{"name":"  "}`, `{"name":"X","repId":"nobody"}`, `{"name":"X","status":"flying"}`} {
		if w := beatCall(api, http.MethodPost, "", body, api.CreateBeat); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d", body, w.Code)
		}
	}
}

func TestPatchBeatKeepsWhatIsNotSent(t *testing.T) {
	api := beatAPI(t)
	w := beatCall(api, http.MethodPatch, "BT-01", `{"status":"Inactive"}`, api.PatchBeat)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var b models.Beat
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if b.Name != "Nakawa" || b.RepID != "FF-01" || b.Status != "inactive" {
		t.Fatalf("patch clobbered fields: %+v", b)
	}
	if w := beatCall(api, http.MethodPatch, "BT-01", `{}`, api.PatchBeat); w.Code != http.StatusBadRequest {
		t.Fatalf("empty patch: %d", w.Code)
	}
	if w := beatCall(api, http.MethodPatch, "BT-99", `{"name":"x"}`, api.PatchBeat); w.Code != http.StatusNotFound {
		t.Fatalf("missing beat: %d", w.Code)
	}
	w = beatCall(api, http.MethodPatch, "BT-01", `{"repId":""}`, api.PatchBeat)
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != http.StatusOK || b.RepID != "" || b.RepName != "" {
		t.Fatalf("clearing the rep: %d %+v", w.Code, b)
	}
}

func TestDeleteBeatRefusesWhileInUse(t *testing.T) {
	api := beatAPI(t)
	// FF-01 walks BT-01.
	w := beatCall(api, http.MethodDelete, "BT-01", ``, api.DeleteBeat)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "1 field rep") {
		t.Fatalf("in use: %d %s", w.Code, w.Body.String())
	}
	created := beatCall(api, http.MethodPost, "", `{"name":"Spare"}`, api.CreateBeat)
	var b models.Beat
	_ = json.Unmarshal(created.Body.Bytes(), &b)
	if w := beatCall(api, http.MethodDelete, b.ID, ``, api.DeleteBeat); w.Code != http.StatusNoContent {
		t.Fatalf("unused: %d %s", w.Code, w.Body.String())
	}
	if w := beatCall(api, http.MethodDelete, b.ID, ``, api.DeleteBeat); w.Code != http.StatusNotFound {
		t.Fatalf("twice: %d", w.Code)
	}
}
