package handlers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/alvor-technologies/iag-platform-go/approvalchain/chainstore"

	"github.com/iag/dms/backend/internal/config"
	"github.com/iag/dms/backend/internal/events"
	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/storage"
	"github.com/iag/dms/backend/internal/store"
)

type API struct {
	Repo    *store.Repository
	Cfg     config.Config
	Events  *events.Bus
	Finance *financeclient.Client
	Storage storage.Store
	// Chains holds the approval chains when APPROVAL_CHAINS_FROM_DB is on;
	// nil keeps the rules in code.
	Chains *chainstore.Store
}

func (h *API) Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "service": h.Cfg.ServiceName})
}

func (h *API) Ready(c *gin.Context) {
	if err := h.Repo.Ping(c.Request.Context()); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready", "service": h.Cfg.ServiceName})
}

func (h *API) Overview(c *gin.Context) {
	v, err := h.Repo.Overview()
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, v)
}

func (h *API) Search(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "18"))
	results, err := h.Repo.Search(c.Query("q"), limit)
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}
