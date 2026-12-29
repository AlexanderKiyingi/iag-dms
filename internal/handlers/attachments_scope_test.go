package handlers

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	platformauth "github.com/alvor-technologies/iag-platform-go/authclient"

	"github.com/iag/dms/backend/internal/ctxkeys"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/storage"
	"github.com/iag/dms/backend/internal/store"
)

func attachAPI(t *testing.T) *API {
	t.Helper()
	disk, err := storage.NewDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &API{Repo: store.NewMemoryWith(store.Fixture{}), Storage: disk}
}

// attachCall runs h as a caller holding perms, from the app named by app.
func attachCall(api *API, req *http.Request, perms []string, app string, id string, h func(*API, *gin.Context)) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if app != "" {
		req.Header.Set("X-IAG-App", app)
	}
	c.Request = req
	c.Set(ctxkeys.Claims, &platformauth.Claims{PrincipalType: platformauth.PrincipalUser, Permissions: perms})
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	h(api, c)
	return w
}

func uploadReq(t *testing.T) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "permit.pdf")
	_, _ = fw.Write([]byte("%PDF-1.4 test"))
	_ = mw.WriteField("ownerType", "fleet:vehicles")
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/attachments", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

var staffPerms = []string{models.PermAttachments}

func upload(t *testing.T, api *API, app string) models.Attachment {
	t.Helper()
	w := attachCall(api, uploadReq(t), staffPerms, app, "", (*API).UploadAttachment)
	if w.Code != http.StatusCreated {
		t.Fatalf("upload from %s: %d %s", app, w.Code, w.Body.String())
	}
	var a models.Attachment
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func listed(t *testing.T, w *httptest.ResponseRecorder) []models.Attachment {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	var out struct{ Items []models.Attachment }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}

func TestAttachmentsAreScopedToTheCallersApp(t *testing.T) {
	api := attachAPI(t)
	fleet := upload(t, api, "iag-fleet")
	hr := upload(t, api, "IAG-HR")
	if fleet.App != "iag-fleet" || hr.App != "iag-hr" {
		t.Fatalf("apps recorded as %q and %q", fleet.App, hr.App)
	}

	list := func(perms []string, app string) []models.Attachment {
		return listed(t, attachCall(api, httptest.NewRequest(http.MethodGet, "/v1/attachments", nil), perms, app, "", (*API).ListAttachments))
	}
	if got := list(staffPerms, "iag-fleet"); len(got) != 1 || got[0].ID != fleet.ID {
		t.Fatalf("fleet staff list = %+v, want only the fleet file", got)
	}
	if got := list([]string{"dms.view_overview"}, ""); len(got) != 2 {
		t.Fatalf("full view list = %d files, want 2", len(got))
	}

	download := func(id, app string) int {
		req := httptest.NewRequest(http.MethodGet, "/v1/attachments/"+id+"/download", nil)
		return attachCall(api, req, staffPerms, app, id, (*API).DownloadAttachment).Code
	}
	if code := download(fleet.ID, "iag-fleet"); code != http.StatusOK {
		t.Fatalf("own file download = %d, want 200", code)
	}
	if code := download(hr.ID, "iag-fleet"); code != http.StatusNotFound {
		t.Fatalf("another app's file = %d, want 404", code)
	}
}

func TestScopedCallerMustNameTheApp(t *testing.T) {
	api := attachAPI(t)
	if w := attachCall(api, uploadReq(t), staffPerms, "", "", (*API).UploadAttachment); w.Code != http.StatusBadRequest {
		t.Fatalf("upload without X-IAG-App = %d, want 400", w.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/attachments", nil)
	if w := attachCall(api, req, staffPerms, "", "", (*API).ListAttachments); w.Code != http.StatusBadRequest {
		t.Fatalf("list without X-IAG-App = %d, want 400", w.Code)
	}
	// A header that is not an app slug counts as none.
	req = httptest.NewRequest(http.MethodGet, "/v1/attachments", nil)
	if w := attachCall(api, req, staffPerms, "x' OR 1=1", "", (*API).ListAttachments); w.Code != http.StatusBadRequest {
		t.Fatalf("list with a junk X-IAG-App = %d, want 400", w.Code)
	}
}

// A file uploaded while a form was open belongs to the record once it is saved,
// and only within the app that uploaded it.
func TestLinkAttachmentsToASavedRecord(t *testing.T) {
	api := attachAPI(t)
	file := upload(t, api, "iag-fleet")
	link := func(perms []string, app, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/attachments/link", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		return attachCall(api, req, perms, app, "", (*API).LinkAttachments)
	}
	body := `{"ownerType":"fleet:vehicles","ownerId":"V-1","add":["` + file.ID + `"]}`

	if w := link(staffPerms, "", body); w.Code != http.StatusBadRequest {
		t.Fatalf("no app = %d, want 400", w.Code)
	}
	if w := link([]string{"dms.view_overview"}, "iag-hr", body); w.Code != http.StatusConflict {
		t.Fatalf("another app's file = %d, want 409", w.Code)
	}
	if w := link(staffPerms, "iag-fleet", `{"ownerType":"fleet:vehicles","add":["x"]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("no record = %d, want 400", w.Code)
	}
	if got := listed(t, link(staffPerms, "iag-fleet", body)); len(got) != 1 || got[0].OwnerID != "V-1" || got[0].URL == "" {
		t.Fatalf("linked = %+v", got)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/attachments?ownerType=fleet:vehicles&ownerId=V-1", nil)
	if got := listed(t, attachCall(api, req, staffPerms, "iag-fleet", "", (*API).ListAttachments)); len(got) != 1 {
		t.Fatalf("record's files = %+v, want 1", got)
	}
}
