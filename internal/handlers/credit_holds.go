package handlers

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/alvor-technologies/iag-platform-go/apierr"
)

// refuseIfOnCreditHold writes a 409 and returns true when Finance has the
// order's customer on credit hold. It guards NEW orders only; orders already
// placed are untouched. Off unless FINANCE_CREDIT_HOLD_ENABLED. If the hold
// cannot be read the order goes ahead (fail open): a database fault must not
// stop all selling, and Finance still sees the order.
func (h *API) refuseIfOnCreditHold(c *gin.Context, outletID, distributorID string) bool {
	if !h.Cfg.FinanceCreditHoldEnabled {
		return false
	}
	hold, held, err := h.Repo.CreditHoldForOrder(c.Request.Context(), outletID, distributorID)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "dms: credit hold check failed", "err", err)
		return false
	}
	if !held {
		return false
	}
	apierr.JSONWith(c, http.StatusConflict, hold.Message(), gin.H{"creditHold": hold})
	return true
}

// GetCreditHold answers GET /v1/credit-holds/:code: whether Finance has the
// customer (by Finance customer code) on credit hold.
func (h *API) GetCreditHold(c *gin.Context) {
	hold, err := h.Repo.CreditHoldFor(c.Request.Context(), c.Param("code"))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"enforced": h.Cfg.FinanceCreditHoldEnabled, "hold": hold})
}

// ListCreditHolds answers GET /v1/credit-holds: customers now on hold.
func (h *API) ListCreditHolds(c *gin.Context) {
	items, err := h.Repo.ListCreditHolds(c.Request.Context())
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"enforced": h.Cfg.FinanceCreditHoldEnabled, "data": items})
}

// GetOutletCreditHold answers GET /v1/outlets/:id/credit-hold: whether orders
// for this outlet are blocked, through its own Finance code or its
// distributor's. onHold is false for an outlet with no Finance link.
func (h *API) GetOutletCreditHold(c *gin.Context) {
	hold, held, err := h.Repo.CreditHoldForOutlet(c.Request.Context(), c.Param("id"))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	resp := gin.H{"enforced": h.Cfg.FinanceCreditHoldEnabled, "onHold": held}
	if held {
		resp["hold"] = hold
		resp["message"] = hold.Message()
	}
	c.JSON(http.StatusOK, resp)
}
