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
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"

	"github.com/alvor-technologies/iag-platform-go/apierr"
)

// creditOrder is what Finance's credit-check needs to know about the order.
// Ref is the order's own number (SO-...): an override is created for it.
type creditOrder struct {
	Amount   float64
	Currency string
	Ref      string
	RaisedBy string
}

// creditCheckOn: with FINANCE_CREDIT_CHECK_ENABLED and a Finance address, a
// credit-limit hold is settled by Finance's credit-check at confirmation
// instead of refusing the order at creation.
func (h *API) creditCheckOn() bool {
	return h.Cfg.FinanceCreditCheckEnabled && h.Finance.Enabled()
}

// creditLimitWarning is the calm note on a draft order created for a customer
// that is over its credit limit.
func creditLimitWarning(hold store.CreditHold) string {
	return fmt.Sprintf("%s is over its credit limit. The order was saved as a draft; Finance's credit check will run when it is submitted, and it can only go ahead if Finance allows it.", hold.Name())
}

// holdForOrder returns the credit hold blocking this outlet/distributor, if the
// switch is on and Finance holds the customer. A local database error fails
// open (held=false): a database fault must not stop all selling, and Finance
// still sees the order.
func (h *API) holdForOrder(c *gin.Context, outletID, distributorID string) (store.CreditHold, bool) {
	if !h.Cfg.FinanceCreditHoldEnabled {
		return store.CreditHold{}, false
	}
	hold, held, err := h.Repo.CreditHoldForOrder(c.Request.Context(), outletID, distributorID)
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "dms: credit hold check failed", "err", err)
		return store.CreditHold{}, false
	}
	return hold, held
}

// creditHoldAtCreate decides a NEW order (never ones already placed). It
// writes the refusal and returns refused=true, or returns a warning to put on
// the response. Dunning holds refuse. A hold that is only the credit limit
// refuses too unless the credit check is on, in which case the draft is saved
// with a warning and Finance is asked when the order is submitted.
func (h *API) creditHoldAtCreate(c *gin.Context, outletID, distributorID string) (warning string, refused bool) {
	hold, held := h.holdForOrder(c, outletID, distributorID)
	if !held {
		return "", false
	}
	return h.createDecision(c, hold)
}

// createDecision is creditHoldAtCreate once the hold is known.
func (h *API) createDecision(c *gin.Context, hold store.CreditHold) (warning string, refused bool) {
	if hold.OnlyCreditLimit() && h.creditCheckOn() {
		return creditLimitWarning(hold), false
	}
	apierr.JSONWith(c, http.StatusConflict, hold.Message(), gin.H{"creditHold": hold})
	return "", true
}

// refuseAtConfirm guards moving a draft order out of draft. Only with the
// credit check on (off keeps today's behaviour: refused at create, not here).
// A dunning hold refuses (409). A credit-limit hold asks Finance's
// credit-check with the order's real number and amount: allowed goes ahead,
// refused is a 409 with the usual message, unreachable is a 503 (fail closed).
func (h *API) refuseAtConfirm(c *gin.Context, o models.Order) bool {
	if !h.creditCheckOn() {
		return false
	}
	hold, held := h.holdForOrder(c, o.OutletID, o.DistributorID)
	if !held {
		return false
	}
	return h.refuseForHold(c, hold, creditOrder{Amount: o.AmountUGX, Currency: "UGX", Ref: o.ID, RaisedBy: actorEmail(c)})
}

// refuseForHold decides what a hold means for this order at confirmation. A
// dunning hold (alone or with the credit limit) refuses outright. A hold that
// is ONLY the credit limit asks Finance's credit-check, because a per-order
// override cannot be seen in a customer-level hold: Finance allows it (an
// override covers it, or exposure has fallen) and the order goes ahead,
// refuses and the order is refused, or cannot be reached and the order is
// refused too (fail closed, for credit_limit only).
func (h *API) refuseForHold(c *gin.Context, hold store.CreditHold, ord creditOrder) bool {
	if hold.OnlyCreditLimit() && h.creditCheckOn() {
		req := financeclient.CreditCheckRequest{
			Amount: strconv.FormatFloat(ord.Amount, 'f', -1, 64), Currency: ord.Currency,
			Source: "dms", OrderRef: strings.TrimSpace(ord.Ref), RaisedBy: ord.RaisedBy,
		}
		res, err := h.Finance.CreditCheck(c.Request.Context(), hold.CustomerCode, req)
		if err != nil {
			slog.ErrorContext(c.Request.Context(), "dms: finance credit check failed", "customer", hold.CustomerCode, "err", err)
			apierr.JSONWith(c, http.StatusServiceUnavailable,
				fmt.Sprintf("The credit check for %s couldn't be done just now, so the order wasn't submitted. Please try again in a moment.", hold.Name()),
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
