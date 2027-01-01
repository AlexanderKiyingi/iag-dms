package handlers

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/alvor-technologies/iag-platform-go/apierr"
	"github.com/iag/dms/backend/internal/auth"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

func apierrService(c *gin.Context, msg string) {
	apierr.JSONStatus(c, http.StatusInternalServerError, msg)
}

func apierrStatus(c *gin.Context, status int, msg string) {
	apierr.JSONStatus(c, status, msg)
}

const maxUploadBytes = 25 << 20 // 25 MiB

// callerApp is the frontend making the request, from the X-IAG-App header every
// IAG app sends ("iag-fleet"), normalised to lower case. Anything that is not a
// short app slug reads as no app.
func callerApp(c *gin.Context) string {
	app := strings.ToLower(strings.TrimSpace(c.GetHeader("X-IAG-App")))
	if app == "" || len(app) > 64 {
		return ""
	}
	for _, r := range app {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return ""
		}
	}
	return app
}

// seesEveryApp reports whether the caller has Distribution's full view of the
// file store. Everyone else (dms.attachments) is held to their own app's files.
func seesEveryApp(c *gin.Context) bool {
	return auth.HasPerm(c, "dms.view_overview")
}

// appScope is the app filter for a list or a download: "" (every app) for the
// full view, otherwise the caller's app. ok is false, with the 400 written, when
// a scoped caller names no app.
func appScope(c *gin.Context) (app string, ok bool) {
	if seesEveryApp(c) {
		return strings.ToLower(strings.TrimSpace(c.Query("app"))), true
	}
	app = callerApp(c)
	if app == "" {
		badRequest(c, "send the X-IAG-App header naming the app these files belong to")
		return "", false
	}
	return app, true
}

// attachmentURL builds the gateway-reachable download URL for an attachment id.
func (h *API) attachmentURL(id string) string {
	return h.Cfg.PublicAPIURL + h.Cfg.GatewayAPIPrefix + "/v1/attachments/" + id + "/download"
}

// storeUpload reads the multipart "file" field, writes the bytes to object
// storage and persists an attachment row. Shared by the generic upload route
// and the execution-photo route.
func (h *API) storeUpload(c *gin.Context, ownerType, ownerID string) (models.Attachment, bool) {
	app := callerApp(c)
	if app == "" && !seesEveryApp(c) {
		badRequest(c, "send the X-IAG-App header naming the app this file belongs to")
		return models.Attachment{}, false
	}
	folderID := strings.TrimSpace(c.DefaultPostForm("folderId", c.Query("folderId")))
	if folderID != "" {
		exists, err := h.Repo.FolderExists(app, folderID)
		if err != nil {
			writeStoreErr(c, err, "could not check the folder")
			return models.Attachment{}, false
		}
		if !exists {
			badRequest(c, "that folder does not exist")
			return models.Attachment{}, false
		}
	}
	if h.Storage == nil {
		apierrService(c, "attachment storage is not configured")
		return models.Attachment{}, false
	}
	fh, err := c.FormFile("file")
	if err != nil {
		badRequest(c, "multipart field 'file' is required")
		return models.Attachment{}, false
	}
	if fh.Size > maxUploadBytes {
		apierrStatus(c, http.StatusRequestEntityTooLarge, "file exceeds 25MB limit")
		return models.Attachment{}, false
	}
	src, err := fh.Open()
	if err != nil {
		apierrService(c, "cannot read upload")
		return models.Attachment{}, false
	}
	defer src.Close()

	filename := path.Base(fh.Filename)
	contentType := fh.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := "att/" + uuid.NewString() + "/" + sanitizeName(filename)
	size, err := h.Storage.Put(key, contentType, src)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "dms: attachment not stored", "key", key, "bytes", fh.Size, "err", err)
		apierrService(c, "storage write failed")
		return models.Attachment{}, false
	}
	a, err := h.Repo.CreateAttachment(models.Attachment{
		OwnerType:   ownerType,
		OwnerID:     ownerID,
		App:         app,
		Filename:    filename,
		ContentType: contentType,
		Size:        size,
		StorageKey:  key,
		UploadedBy:  auth.ActorName(c),
		FolderID:    folderID,
	})
	if err != nil {
		if derr := h.Storage.Delete(key); derr != nil {
			slog.ErrorContext(c.Request.Context(), "dms: orphaned upload not removed", "key", key, "err", derr)
		}
		slog.ErrorContext(c.Request.Context(), "dms: attachment record failed", "owner", ownerType+"/"+ownerID, "err", err)
		apierrService(c, "attachment record failed")
		return models.Attachment{}, false
	}
	a.URL = h.attachmentURL(a.ID)
	return a, true
}

func (h *API) UploadAttachment(c *gin.Context) {
	ownerType := c.DefaultPostForm("ownerType", c.Query("ownerType"))
	ownerID := c.DefaultPostForm("ownerId", c.Query("ownerId"))
	a, ok := h.storeUpload(c, ownerType, ownerID)
	if !ok {
		return
	}
	h.recordAudit(c, "UploadAttachment", store.AuditDetail("attachment", a.ID, "uploaded"))
	c.JSON(http.StatusCreated, a)
}

func (h *API) ListAttachments(c *gin.Context) {
	app, ok := appScope(c)
	if !ok {
		return
	}
	items, err := h.Repo.ListAttachmentsIn(app, c.Query("ownerType"), c.Query("ownerId"), strings.TrimSpace(c.Query("folderId")))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	for i := range items {
		items[i].URL = h.attachmentURL(items[i].ID)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

// MoveAttachment puts a file of the caller's app in one of its folders, or in
// none when folderId is "".
func (h *API) MoveAttachment(c *gin.Context) {
	app := callerApp(c)
	if app == "" {
		badRequest(c, "send the X-IAG-App header naming the app these files belong to")
		return
	}
	var in struct {
		FolderID *string `json:"folderId"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.FolderID == nil {
		badRequest(c, "folderId is required (empty to take the file out of its folder)")
		return
	}
	a, err := h.Repo.MoveAttachment(app, c.Param("id"), strings.TrimSpace(*in.FolderID))
	if err != nil {
		writeStoreErr(c, err, "could not move the file")
		return
	}
	a.URL = h.attachmentURL(a.ID)
	h.recordAudit(c, "MoveAttachment", store.AuditDetail("attachment", a.ID, "moved to folder "+a.FolderName))
	c.JSON(http.StatusOK, a)
}

// maxLinkIDs bounds one link request; a form holds a handful of files.
const maxLinkIDs = 200

type linkAttachmentsInput struct {
	OwnerType string   `json:"ownerType"`
	OwnerID   string   `json:"ownerId"`
	Add       []string `json:"add"`
	Remove    []string `json:"remove"`
}

// LinkAttachments ties uploaded files to the record that was saved with them,
// and lets go of the ones taken off it. A form uploads before its record exists,
// and most services keep no list of files, so without this the saved record had
// no way back to them. It answers with the record's files as they now stand.
//
// Every caller, the full view included, works on the files of the app it names.
func (h *API) LinkAttachments(c *gin.Context) {
	app := callerApp(c)
	if app == "" {
		badRequest(c, "send the X-IAG-App header naming the app these files belong to")
		return
	}
	var in linkAttachmentsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	in.OwnerType, in.OwnerID = strings.TrimSpace(in.OwnerType), strings.TrimSpace(in.OwnerID)
	if in.OwnerType == "" || in.OwnerID == "" {
		badRequest(c, "ownerType and ownerId are required")
		return
	}
	if len(in.Add)+len(in.Remove) > maxLinkIDs {
		badRequest(c, "too many files in one request")
		return
	}
	items, err := h.Repo.LinkAttachments(app, in.OwnerType, in.OwnerID, in.Add, in.Remove)
	if errors.Is(err, store.ErrConflict) {
		conflict(c, "a file is missing or already belongs to another record")
		return
	}
	if err != nil {
		writeStoreErr(c, err, "could not attach the files")
		return
	}
	for i := range items {
		items[i].URL = h.attachmentURL(items[i].ID)
	}
	h.recordAudit(c, "LinkAttachments", store.AuditDetail(in.OwnerType, in.OwnerID,
		fmt.Sprintf("files attached: %s; taken off: %s", strings.Join(in.Add, ", "), strings.Join(in.Remove, ", "))))
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

// ListExecutionPhotos returns attachments linked to a retail-execution task.
func (h *API) ListExecutionPhotos(c *gin.Context) {
	items, err := h.Repo.ListAttachments("", "execution", c.Param("id"))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	for i := range items {
		items[i].URL = h.attachmentURL(items[i].ID)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

func (h *API) DownloadAttachment(c *gin.Context) {
	app, ok := appScope(c)
	if !ok {
		return
	}
	a, err := h.Repo.GetAttachment(c.Param("id"))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	// Another app's file answers as if it did not exist, so ids cannot be
	// probed across apps.
	if app != "" && a.App != app {
		notFound(c)
		return
	}
	if h.Storage == nil {
		apierrService(c, "attachment storage is not configured")
		return
	}
	rc, err := h.Storage.Open(a.StorageKey)
	if err != nil {
		notFound(c)
		return
	}
	defer rc.Close()
	c.Header("Content-Disposition", "inline; filename=\""+a.Filename+"\"")
	c.DataFromReader(http.StatusOK, a.Size, a.ContentType, rc, nil)
}

// UploadExecutionPhoto attaches a photo to a retail-execution task.
func (h *API) UploadExecutionPhoto(c *gin.Context) {
	id := c.Param("id")
	a, ok := h.storeUpload(c, "execution", id)
	if !ok {
		return
	}
	h.publish(c, "dms.execution.photo_added", gin.H{"executionId": id, "attachmentId": a.ID})
	h.recordAudit(c, "UploadExecutionPhoto", store.AuditDetail("execution", id, "photo added"))
	c.JSON(http.StatusCreated, a)
}

func sanitizeName(name string) string {
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.TrimSpace(name)
	if name == "" {
		return "file"
	}
	return name
}
