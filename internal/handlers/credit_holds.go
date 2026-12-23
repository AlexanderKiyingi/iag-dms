package handlers

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/middleware"
	"github.com/iag/dms/backend/internal/store"

	"github.com/alvor-technologies/iag-platform-go/apierr"
)

// creditOrder is what Finance's credit-check needs to know about the order.
type creditOrder struct {
	Amount   float64
	Currency string
	Ref      string
	RaisedBy string
}

// refuseIfOnCreditHold writes a 409 (or a 503 when Finance cannot be asked)
// and returns true when the order's customer is on credit hold. It guards NEW
// orders only; orders already placed are untouched. Off unless
// FINANCE_CREDIT_HOLD_ENABLED. If the hold cannot be read from the local
// database the order goes ahead (fail open): a database fault must not stop
// all selling, and Finance still sees the order.
func (h *API) refuseIfOnCreditHold(c *gin.Context, outletID, distributorID string, ord creditOrder) bool {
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
	return h.refuseForHold(c, hold, ord)
}

// refuseForHold decides what a hold means for this order. A dunning hold (or a
// credit-limit hold with the check off) refuses outright. A hold that is ONLY
// the credit limit asks Finance's credit-check for this order, because a
// per-order override cannot be seen in a customer-level hold: Finance allows it
// (an override covers it, or exposure has fallen) and the order goes ahead,
// refuses and the order is refused as before, or cannot be reached and the
// order is refused too (fail closed, for credit_limit only).
func (h *API) refuseForHold(c *gin.Context, hold store.CreditHold, ord creditOrder) bool {
	if hold.OnlyCreditLimit() && h.Cfg.FinanceCreditCheckEnabled && h.Finance.Enabled() {
		req := financeclient.CreditCheckRequest{
			Amount: strconv.FormatFloat(ord.Amount, 'f', -1, 64), Currency: ord.Currency,
			Source: "dms", OrderRef: strings.TrimSpace(ord.Ref), RaisedBy: ord.RaisedBy,
		}
		res, err := h.Finance.CreditCheck(c.Request.Context(), hold.CustomerCode, req)
		if err != nil {
			slog.ErrorContext(c.Request.Context(), "dms: finance credit check failed", "customer", hold.CustomerCode, "err", err)
			apierr.JSONWith(c, http.StatusServiceUnavailable,
				fmt.Sprintf("The credit check for %s couldn't be done just now, so the order wasn't placed. Please try again in a moment.", hold.Name()),
				gin.H{"creditHold": hold})
			return true
		}
		if res.Allowed {
			return false
		}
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

// actorEmail is the signed-in person's email (Finance never lets them allow
// their own order), or "" when the token has none.
func actorEmail(c *gin.Context) string {
	if cl, ok := middleware.Claims(c); ok && cl != nil {
		return strings.TrimSpace(cl.Email)
	}
	return ""
}
