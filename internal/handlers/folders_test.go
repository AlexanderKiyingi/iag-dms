package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/db"
	dmsdb "github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/migrate"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/storage"
	"github.com/iag/dms/backend/internal/store"
)

func folderAPI(t *testing.T) *API {
	t.Helper()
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
	// Own rows only: start clean.
	_, _ = pool.Exec(ctx, `DELETE FROM dms_attachments WHERE owner_type = 'folder-test'`)
	_, _ = pool.Exec(ctx, `DELETE FROM dms_folders WHERE app LIKE 'folder-test-%'`)
	disk, err := storage.NewDiskStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &API{Repo: store.New(pool), Storage: disk}
}

func fcall(api *API, method, path, app, body string, params gin.Params, h func(*API, *gin.Context)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := attachCall(api, req, staffPerms, app, "", h)
	_ = params
	return w
}

// fcallID is fcall on a route with an :id.
func fcallID(api *API, method, app, id, body string, h func(*API, *gin.Context)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/v1/x/"+id, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	return attachCall(api, req, staffPerms, app, id, h)
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder, want int) T {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d (want %d): %s", w.Code, want, w.Body.String())
	}
	var v T
	if want != http.StatusNoContent {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func TestFoldersPerAppTreeAndFiles(t *testing.T) {
	api := folderAPI(t)
	const a, b = "folder-test-a", "folder-test-b"

	// No app header: refused.
	if w := fcall(api, http.MethodGet, "/v1/folders", "", "", nil, (*API).ListFolders); w.Code != http.StatusBadRequest {
		t.Fatalf("no app: %d", w.Code)
	}

	root := decode[models.Folder](t, fcall(api, http.MethodPost, "/v1/folders", a, `{"name":"Contracts","description":"All"}`, nil, (*API).CreateFolder), http.StatusCreated)
	sub := decode[models.Folder](t, fcall(api, http.MethodPost, "/v1/folders", a, `{"name":"2027","parentId":"`+root.ID+`"}`, nil, (*API).CreateFolder), http.StatusCreated)
	if sub.ParentName != "Contracts" {
		t.Fatalf("parent name %q", sub.ParentName)
	}

	// Duplicate name in the same place (any case) is refused with plain words; the same name in another parent or app is fine.
	w := fcall(api, http.MethodPost, "/v1/folders", a, `{"name":"contracts"}`, nil, (*API).CreateFolder)
	if w.Code != http.StatusConflict || !bytes.Contains(w.Body.Bytes(), []byte("already exists")) {
		t.Fatalf("duplicate: %d %s", w.Code, w.Body.String())
	}
	decode[models.Folder](t, fcall(api, http.MethodPost, "/v1/folders", a, `{"name":"Contracts","parentId":"`+root.ID+`"}`, nil, (*API).CreateFolder), http.StatusCreated)
	other := decode[models.Folder](t, fcall(api, http.MethodPost, "/v1/folders", b, `{"name":"Contracts"}`, nil, (*API).CreateFolder), http.StatusCreated)

	// One app never sees or touches another's folders.
	list := decode[struct{ Items []models.Folder }](t, fcall(api, http.MethodGet, "/v1/folders", b, "", nil, (*API).ListFolders), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].ID != other.ID {
		t.Fatalf("app b sees %+v", list.Items)
	}
	if w := fcallID(api, http.MethodPatch, b, root.ID, `{"name":"Hijack"}`, (*API).UpdateFolder); w.Code != http.StatusNotFound {
		t.Fatalf("other app rename: %d", w.Code)
	}
	if w := fcallID(api, http.MethodDelete, b, sub.ID, "", (*API).DeleteFolder); w.Code != http.StatusNotFound {
		t.Fatalf("other app delete: %d", w.Code)
	}
	if w := fcall(api, http.MethodPost, "/v1/folders", b, `{"name":"X","parentId":"`+root.ID+`"}`, nil, (*API).CreateFolder); w.Code != http.StatusNotFound {
		t.Fatalf("other app parent: %d", w.Code)
	}

	// Upload into a folder; the file shows the folder's name; another app's folder is refused.
	up := func(app, folder string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "deal.pdf")
		_, _ = fw.Write([]byte("%PDF-1.4"))
		_ = mw.WriteField("ownerType", "folder-test")
		if folder != "" {
			_ = mw.WriteField("folderId", folder)
		}
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/v1/attachments", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		return attachCall(api, req, staffPerms, app, "", (*API).UploadAttachment)
	}
	if w := up(b, root.ID); w.Code != http.StatusBadRequest {
		t.Fatalf("upload into another app's folder: %d", w.Code)
	}
	att := decode[models.Attachment](t, up(a, sub.ID), http.StatusCreated)
	loose := decode[models.Attachment](t, up(a, ""), http.StatusCreated)

	files := func(q string) []models.Attachment {
		req := httptest.NewRequest(http.MethodGet, "/v1/attachments?ownerType=folder-test"+q, nil)
		return decode[struct{ Items []models.Attachment }](t, attachCall(api, req, staffPerms, a, "", (*API).ListAttachments), http.StatusOK).Items
	}
	if got := files("&folderId=" + sub.ID); len(got) != 1 || got[0].ID != att.ID || got[0].FolderName != "2027" {
		t.Fatalf("in folder: %+v", got)
	}
	if got := files("&folderId=none"); len(got) != 1 || got[0].ID != loose.ID || got[0].FolderID != "" {
		t.Fatalf("no folder: %+v", got)
	}
	if got := files(""); len(got) != 2 {
		t.Fatalf("all: %+v", got)
	}

	// A non-empty folder cannot be removed (files, or folders).
	for _, id := range []string{sub.ID, root.ID} {
		w := fcallID(api, http.MethodDelete, a, id, "", (*API).DeleteFolder)
		if w.Code != http.StatusConflict || !bytes.Contains(w.Body.Bytes(), []byte("not empty")) {
			t.Fatalf("delete non-empty %s: %d %s", id, w.Code, w.Body.String())
		}
	}

	// Rename moves nothing: the file keeps its folder, under the new name.
	decode[models.Folder](t, fcallID(api, http.MethodPatch, a, sub.ID, `{"name":"Year 2027"}`, (*API).UpdateFolder), http.StatusOK)
	if got := files("&folderId=" + sub.ID); len(got) != 1 || got[0].FolderName != "Year 2027" {
		t.Fatalf("after rename: %+v", got)
	}

	// Move a file: into another folder, refused into another app's, then out.
	moved := decode[models.Attachment](t, fcallID(api, http.MethodPatch, a, att.ID, `{"folderId":"`+root.ID+`"}`, (*API).MoveAttachment), http.StatusOK)
	if moved.FolderID != root.ID || moved.FolderName != "Contracts" {
		t.Fatalf("moved: %+v", moved)
	}
	if w := fcallID(api, http.MethodPatch, a, att.ID, `{"folderId":"`+other.ID+`"}`, (*API).MoveAttachment); w.Code != http.StatusNotFound {
		t.Fatalf("move into other app's folder: %d", w.Code)
	}
	if w := fcallID(api, http.MethodPatch, b, att.ID, `{"folderId":""}`, (*API).MoveAttachment); w.Code != http.StatusNotFound {
		t.Fatalf("other app moves my file: %d", w.Code)
	}
	out := decode[models.Attachment](t, fcallID(api, http.MethodPatch, a, att.ID, `{"folderId":""}`, (*API).MoveAttachment), http.StatusOK)
	if out.FolderID != "" {
		t.Fatalf("taken out: %+v", out)
	}

	// Move a folder to the top level, not into itself or below; then the emptied ones can go.
	if w := fcallID(api, http.MethodPatch, a, root.ID, `{"parentId":"`+sub.ID+`"}`, (*API).UpdateFolder); w.Code != http.StatusConflict {
		t.Fatalf("move into own child: %d", w.Code)
	}
	top := decode[models.Folder](t, fcallID(api, http.MethodPatch, a, sub.ID, `{"parentId":""}`, (*API).UpdateFolder), http.StatusOK)
	if top.ParentID != "" {
		t.Fatalf("top level: %+v", top)
	}
	_ = decode[struct{}](t, fcallID(api, http.MethodDelete, a, sub.ID, "", (*API).DeleteFolder), http.StatusNoContent)
}
