package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/alvor-technologies/iag-platform-go/apierr"
	"github.com/iag/dms/backend/internal/auth"
	"github.com/iag/dms/backend/internal/financeclient"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

// FinanceSaleChanged is the event Finance books a sale from.
const FinanceSaleChanged = "distribution.sale.changed"

// SendFinanceSale stores a sale's state for Finance in the event outbox.
func (h *API) SendFinanceSale(ctx context.Context, sale models.FinanceSaleState) error {
	return h.Events.PublishStored(ctx, FinanceSaleChanged, sale.ID, sale)
}

// syncFinanceSale tells Finance about a sale that just changed. The change is
// already saved, so a failure is logged; the regular sweep sends it later.
func (h *API) syncFinanceSale(c *gin.Context, invoiceIDs ...string) {
	seen := map[string]bool{"": true}
	for _, id := range invoiceIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := h.Repo.SyncFinanceSale(c.Request.Context(), id, h.SendFinanceSale); err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.ErrorContext(c.Request.Context(), "dms: sale not queued for finance; the sweep will retry", "invoice", id, "err", err)
		}
	}
}

func (h *API) withFinance(c *gin.Context, items []models.SecondaryInvoice) []models.SecondaryInvoice {
	sales, err := h.Repo.FinanceSales(c.Request.Context())
	if err != nil {
		slog.ErrorContext(c.Request.Context(), "dms: finance status not read", "err", err)
		return items
	}
	out := make([]models.SecondaryInvoice, len(items))
	for i, inv := range items {
		if f, ok := sales[inv.ID]; ok {
			inv.Finance = &f
		}
		out[i] = inv
	}
	return out
}

// GetSalesSettings answers GET /v1/sales-settings: the choices, and what
// Finance offers to choose from.
func (h *API) GetSalesSettings(c *gin.Context) {
	set, err := h.Repo.SalesSettings(c.Request.Context())
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	h.salesSettingsJSON(c, set)
}

func (h *API) salesSettingsJSON(c *gin.Context, set models.SalesSettings) {
	codes, err := h.Repo.TaxCodes(c.Request.Context())
	if codes == nil {
		codes = []models.TaxCode{}
	}
	counts := map[string]int{store.FinanceSent: 0, store.FinanceWaiting: 0, store.FinanceNotSent: 0}
	sales, serr := h.Repo.FinanceSales(c.Request.Context())
	if serr != nil {
		writeStoreErr(c, serr, loadFailed)
		return
	}
	// What Finance could not book, in its own words. Finance tries again by
	// itself once the cause is put right.
	refused := []financeclient.UnbookedSale{}
	if set.SendToFinance && h.Finance.Enabled() {
		if list, err := h.Finance.UnbookedSales(c.Request.Context()); err != nil {
			slog.WarnContext(c.Request.Context(), "dms: finance's unbooked sales not read", "err", err)
		} else if list != nil {
			refused = list
		}
	}
	accounts := []financeclient.ReceivingAccount{}
	if h.Finance.Enabled() {
		if list, err := h.Finance.ReceivingAccounts(c.Request.Context()); err != nil {
			slog.WarnContext(c.Request.Context(), "dms: finance's accounts not read", "err", err)
		} else if list != nil {
			accounts = list
		}
	}
	waiting := []models.FinanceSale{}
	for _, s := range sales {
		counts[s.Status]++
		if s.Status == store.FinanceWaiting {
			waiting = append(waiting, s)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"settings": set, "taxCodes": codes, "financeConnected": err == nil,
		"eventsOn": h.Events != nil && h.Events.UsesOutbox(), "paymentMethods": store.PaymentMethods, "accounts": accounts,
		"sales": counts, "waiting": waiting, "notBooked": refused,
	})
}

// PutSalesSettings answers PUT /v1/sales-settings.
func (h *API) PutSalesSettings(c *gin.Context) {
	var in models.SalesSettings
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	if in.SendToFinance && (h.Events == nil || !h.Events.UsesOutbox()) {
		apierr.JSONStatus(c, http.StatusConflict, "Sales can't be sent to Finance yet: this service's event messages are switched off (EVENT_BUS_ENABLED)")
		return
	}
	set, err := h.Repo.SaveSalesSettings(c.Request.Context(), in, auth.ActorName(c))
	if err != nil {
		secondaryErr(c, err, "update failed")
		return
	}
	h.recordAudit(c, "UpdateSalesSettings", store.AuditDetail("sales-settings", "1", "updated"))
	if _, err := h.Repo.SyncFinanceSales(c.Request.Context(), h.SendFinanceSale); err != nil {
		slog.ErrorContext(c.Request.Context(), "dms: sales not all queued for finance; the sweep will retry", "err", err)
	}
	h.salesSettingsJSON(c, set)
}

// PreviewInvoiceTax answers POST /v1/secondary-invoices/tax-preview: the tax
// these lines would carry, for a form to show before saving. Nothing is stored.
func (h *API) PreviewInvoiceTax(c *gin.Context) {
	var in struct {
		Lines []models.SecondaryInvoiceLine `json:"lines"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	inv, err := h.Repo.PreviewInvoiceTax(c.Request.Context(), in.Lines)
	if err != nil {
		secondaryErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"taxed": inv.TaxedByFinance, "pricesIncludeTax": inv.PricesIncludeTax,
		"netUgx": inv.NetUGX, "taxUgx": inv.TaxUGX, "amountUgx": inv.AmountUGX, "lines": inv.Lines,
	})
}
