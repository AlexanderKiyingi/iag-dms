package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/internal/auth"
	"github.com/iag/dms/backend/internal/store"
)

// Folders for the shared file store. Every caller, the full view included,
// works on the folders of the app named by X-IAG-App.

func folderApp(c *gin.Context) (string, bool) {
	app := callerApp(c)
	if app == "" {
		badRequest(c, "send the X-IAG-App header naming the app these folders belong to")
		return "", false
	}
	return app, true
}

func (h *API) ListFolders(c *gin.Context) {
	app, ok := folderApp(c)
	if !ok {
		return
	}
	items, err := h.Repo.ListFolders(app)
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

func (h *API) CreateFolder(c *gin.Context) {
	app, ok := folderApp(c)
	if !ok {
		return
	}
	var in struct {
		Name        string `json:"name"`
		ParentID    string `json:"parentId"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Name) == "" {
		badRequest(c, "give the folder a name")
		return
	}
	f, err := h.Repo.CreateFolder(app, in.Name, strings.TrimSpace(in.ParentID), in.Description, auth.ActorName(c))
	if err != nil {
		writeStoreErr(c, err, "could not create the folder")
		return
	}
	h.recordAudit(c, "CreateFolder", store.AuditDetail("folder", f.ID, "created"))
	c.JSON(http.StatusCreated, f)
}

func (h *API) UpdateFolder(c *gin.Context) {
	app, ok := folderApp(c)
	if !ok {
		return
	}
	var in struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		ParentID    *string `json:"parentId"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		badRequest(c, "give the folder a name")
		return
	}
	f, err := h.Repo.UpdateFolder(app, c.Param("id"), store.FolderPatch{Name: in.Name, Description: in.Description, ParentID: in.ParentID})
	if err != nil {
		writeStoreErr(c, err, "could not change the folder")
		return
	}
	h.recordAudit(c, "UpdateFolder", store.AuditDetail("folder", f.ID, "changed"))
	c.JSON(http.StatusOK, f)
}

func (h *API) DeleteFolder(c *gin.Context) {
	app, ok := folderApp(c)
	if !ok {
		return
	}
	if err := h.Repo.DeleteFolder(app, c.Param("id")); err != nil {
		writeStoreErr(c, err, "could not remove the folder")
		return
	}
	h.recordAudit(c, "DeleteFolder", store.AuditDetail("folder", c.Param("id"), "removed"))
	c.Status(http.StatusNoContent)
	c.Writer.WriteHeaderNow()
}
