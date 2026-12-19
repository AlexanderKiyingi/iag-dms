package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/alvor-technologies/iag-platform-go/apierr"
	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

// checkFinanceCustomer resolves a Finance customer code a distributor or
// outlet is being linked to (decision C1: Finance owns IAG's customers). ""
// clears the link and needs no check. Otherwise the code must be one of
// Finance's active customers; it comes back in Finance's own spelling. On
// failure the response is written and ok is false: 422 for a code Finance
// does not have, 503 when Finance cannot be asked, so an unchecked code is
// never stored.
func (h *API) checkFinanceCustomer(c *gin.Context, code string) (string, bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return "", true
	}
	if h.Finance == nil || !h.Finance.Enabled() {
		apierr.JSONStatus(c, http.StatusServiceUnavailable, "Finance isn't connected, so the customer code can't be checked")
		return "", false
	}
	cu, found, err := h.Finance.FindCustomer(c.Request.Context(), code)
	if err != nil {
		slog.WarnContext(c.Request.Context(), "dms: finance customer lookup failed", "err", err)
		apierr.JSONStatus(c, http.StatusServiceUnavailable, "Finance can't be reached, so the customer code can't be checked; try again shortly")
		return "", false
	}
	if !found {
		apierr.JSONStatus(c, http.StatusUnprocessableEntity, "\""+code+"\" is not an active Finance customer")
		return "", false
	}
	return cu.Code, true
}

// ListFinanceCustomers answers GET /v1/finance/customers: Finance's active
// customers, for the pickers that link a distributor or a directly invoiced
// outlet. connected is false when DMS has no Finance address.
func (h *API) ListFinanceCustomers(c *gin.Context) {
	items, err := h.Finance.ListCustomers(c.Request.Context())
	if errors.Is(err, financeclient.ErrNotConfigured) {
		c.JSON(http.StatusOK, gin.H{"data": []any{}, "connected": false})
		return
	}
	if err != nil {
		slog.WarnContext(c.Request.Context(), "dms: finance customers unavailable", "err", err)
		apierr.JSONStatus(c, http.StatusBadGateway, "Finance's customers can't be reached")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": items, "connected": true})
}

// PatchDistributor answers PATCH /v1/distributors/:id. Only the named fields
// change; financeCustomerCode must be one of Finance's customers.
func (h *API) PatchDistributor(c *gin.Context) {
	var patch models.DistributorPatch
	if err := bindJSONCoerced(c, &patch); err != nil {
		badRequest(c, "invalid body")
		return
	}
	if patch.IsEmpty() {
		badRequest(c, "at least one field required")
		return
	}
	if patch.FinanceCustomerCode != nil {
		cur, err := h.Repo.GetDistributor(c.Param("id"))
		if err != nil {
			writeStoreErr(c, err, "update failed")
			return
		}
		if !strings.EqualFold(strings.TrimSpace(*patch.FinanceCustomerCode), cur.FinanceCustomerCode) {
			code, ok := h.checkFinanceCustomer(c, *patch.FinanceCustomerCode)
			if !ok {
				return
			}
			patch.FinanceCustomerCode = &code
		} else {
			patch.FinanceCustomerCode = &cur.FinanceCustomerCode
		}
	}
	d, err := h.Repo.PatchDistributor(c.Param("id"), patch)
	if err != nil {
		if errors.Is(err, store.ErrInvalidInput) {
			badRequest(c, err.Error())
			return
		}
		writeStoreErr(c, err, "update failed")
		return
	}
	h.publish(c, "dms.distributor.updated", gin.H{"id": d.ID, "name": d.Name, "financeCustomerCode": d.FinanceCustomerCode})
	h.recordAudit(c, "PatchDistributor", store.AuditDetail("distributor", d.ID, "updated"))
	c.JSON(http.StatusOK, d)
}
