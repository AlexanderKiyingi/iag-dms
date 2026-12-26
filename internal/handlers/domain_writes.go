package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/internal/auth"
	"github.com/iag/dms/backend/internal/events"
	"github.com/iag/dms/backend/internal/models"
	"github.com/iag/dms/backend/internal/store"
)

// ---- Journey assignments ---------------------------------------------------

func (h *API) ListJourneyAssignments(c *gin.Context) {
	items, err := h.Repo.ListJourneyAssignments(c.Query("repId"), c.Query("date"))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

func (h *API) CreateJourneyAssignment(c *gin.Context) {
	var in models.JourneyAssignmentInput
	if err := bindJSONCoerced(c, &in); err != nil || in.RepID == "" || in.Date == "" || in.BeatID == "" {
		badRequest(c, "repId, date and beatId are required")
		return
	}
	a, err := h.Repo.CreateJourneyAssignment(in)
	if err != nil {
		writeStoreErr(c, err, "create failed")
		return
	}
	h.publish(c, "dms.journey.assigned", gin.H{"id": a.ID, "repId": a.RepID, "beatId": a.BeatID})
	h.recordAudit(c, "CreateJourneyAssignment", store.AuditDetail("journey", a.ID, "assigned"))
	c.JSON(http.StatusCreated, a)
}

func (h *API) PatchJourneyAssignment(c *gin.Context) {
	var patch models.JourneyAssignmentPatch
	if err := bindJSONCoerced(c, &patch); err != nil {
		badRequest(c, "invalid body")
		return
	}
	a, err := h.Repo.PatchJourneyAssignment(c.Param("id"), patch)
	if err != nil {
		writeStoreErr(c, err, "update failed")
		return
	}
	h.recordAudit(c, "PatchJourneyAssignment", store.AuditDetail("journey", a.ID, "updated"))
	c.JSON(http.StatusOK, a)
}

func (h *API) DeleteJourneyAssignment(c *gin.Context) {
	h.deleteEntity(c, "journey", h.Repo.DeleteJourneyAssignment)
}

// ---- Beats -----------------------------------------------------------------

// beatErr: 400 for a bad value, 409 for a beat still in use, 404 missing.
func beatErr(c *gin.Context, err error, failMsg string) {
	secondaryErr(c, err, failMsg)
}

func (h *API) CreateBeat(c *gin.Context) {
	var in store.BeatInput
	if err := bindJSONCoerced(c, &in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	b, err := h.Repo.CreateBeat(in)
	if err != nil {
		beatErr(c, err, "create failed")
		return
	}
	h.publish(c, "dms.beat.created", gin.H{"id": b.ID, "name": b.Name})
	h.recordAudit(c, "CreateBeat", store.AuditDetail("beat", b.ID, "created"))
	c.JSON(http.StatusCreated, b)
}

func (h *API) PatchBeat(c *gin.Context) {
	var in store.BeatInput
	if err := bindJSONCoerced(c, &in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	b, err := h.Repo.UpdateBeat(c.Param("id"), in)
	if err != nil {
		beatErr(c, err, "update failed")
		return
	}
	h.recordAudit(c, "PatchBeat", store.AuditDetail("beat", b.ID, "updated"))
	c.JSON(http.StatusOK, b)
}

func (h *API) DeleteBeat(c *gin.Context) {
	id := c.Param("id")
	if err := h.Repo.DeleteBeat(id); err != nil {
		beatErr(c, err, "delete failed")
		return
	}
	h.publish(c, "dms.beat.deleted", gin.H{"id": id})
	h.recordAudit(c, "Delete beat", store.AuditDetail("beat", id, "deleted"))
	c.Status(http.StatusNoContent)
}

// ---- Field reps ------------------------------------------------------------

func (h *API) CreateRep(c *gin.Context) {
	var in models.FieldRep
	if err := bindJSONCoerced(c, &in); err != nil || strings.TrimSpace(in.Name) == "" {
		badRequest(c, "name is required")
		return
	}
	rep, err := h.Repo.CreateRep(in)
	if err != nil {
		writeStoreErr(c, err, "create failed")
		return
	}
	h.publish(c, "dms.rep.created", gin.H{"id": rep.ID, "name": rep.Name})
	h.recordAudit(c, "CreateRep", store.AuditDetail("field-rep", rep.ID, "created"))
	c.JSON(http.StatusCreated, rep)
}

func (h *API) PatchRep(c *gin.Context) {
	var in models.FieldRep
	if err := bindJSONCoerced(c, &in); err != nil {
		badRequest(c, "invalid body")
		return
	}
	rep, err := h.Repo.UpdateRep(c.Param("id"), in)
	if err != nil {
		writeStoreErr(c, err, "update failed")
		return
	}
	h.recordAudit(c, "PatchRep", store.AuditDetail("field-rep", rep.ID, "updated"))
	c.JSON(http.StatusOK, rep)
}

func (h *API) DeleteRep(c *gin.Context) {
	h.deleteEntity(c, "field-rep", h.Repo.DeleteRep)
}

// ---- Pricing lifecycle -----------------------------------------------------

func (h *API) CreatePricing(c *gin.Context) {
	var in models.PricingInput
	if err := bindJSONCoerced(c, &in); err != nil || in.Name == "" {
		badRequest(c, "name is required")
		return
	}
	p, err := h.Repo.CreatePricing(in, auth.ActorName(c))
	if err != nil {
		writeStoreErr(c, err, "create failed")
		return
	}
	h.publish(c, "dms.pricing.created", gin.H{"id": p.ID, "name": p.Name})
	h.recordAudit(c, "CreatePricing", store.AuditDetail("pricing", p.ID, "created"))
	c.JSON(http.StatusCreated, p)
}

func (h *API) PatchPricing(c *gin.Context) {
	var patch models.PricingPatch
	if err := bindJSONCoerced(c, &patch); err != nil {
		badRequest(c, "invalid body")
		return
	}
	p, err := h.Repo.PatchPricing(c.Param("id"), patch, auth.ActorName(c))
	if err != nil {
		writeStoreErr(c, err, "update failed")
		return
	}
	h.publish(c, "dms.pricing.updated", gin.H{"id": p.ID, "version": p.Version})
	h.recordAudit(c, "PatchPricing", store.AuditDetail("pricing", p.ID, "updated to "+p.Version))
	c.JSON(http.StatusOK, p)
}

func (h *API) ApprovePricing(c *gin.Context) {
	if h.pricingApprovalDenied(c) {
		return
	}
	p, err := h.Repo.ApprovePricing(c.Param("id"), auth.ActorName(c))
	if err != nil {
		writeStoreErr(c, err, "approve failed")
		return
	}
	h.publish(c, "dms.pricing.approved", gin.H{"id": p.ID, "version": p.Version})
	// A pricing template carries no requester address, so the decision goes to
	// the "approvals.dms" audience — whoever an administrator has put on that
	// desk, with NOTIFY_DEFAULT_RECIPIENT as the fallback until it is routed.
	// Approving one changes what every distributor is charged, which is worth a
	// record outside the audit log.
	if h.Events != nil && h.Events.Enabled() {
		h.Events.PublishAlertTo(c.Request.Context(), "", "approvals.dms",
			events.DefaultNotifyRecipient(), "approval.decision", map[string]string{
				"Title": "Pricing approved: " + p.Name,
				"Body": "Pricing template " + p.Name + " (version " +
					p.Version + ") was approved by " + auth.ActorName(c) + ".",
			}, p.ID)
	}
	h.recordAudit(c, "ApprovePricing", store.AuditDetail("pricing", p.ID, "approved"))
	c.JSON(http.StatusOK, p)
}

func (h *API) ListPricingVersions(c *gin.Context) {
	items, err := h.Repo.ListPricingVersions(c.Param("id"))
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

// ---- Report schedules ------------------------------------------------------

func (h *API) ListReportSchedules(c *gin.Context) {
	items, err := h.Repo.ListReportSchedules()
	if err != nil {
		writeStoreErr(c, err, loadFailed)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "data": items})
}

func (h *API) CreateReportSchedule(c *gin.Context) {
	var in models.ReportScheduleInput
	if err := bindJSONCoerced(c, &in); err != nil || in.Recipient == "" {
		badRequest(c, "recipient is required")
		return
	}
	// Only channels that have a report template. Anything else (sms, push)
	// was stored and then failed every run with a template channel mismatch
	// that nobody saw.
	switch in.Channel {
	case "", "email", "whatsapp", "in_app":
	default:
		badRequest(c, "channel must be email, whatsapp or in_app")
		return
	}
	s, err := h.Repo.CreateReportSchedule(in)
	if err != nil {
		writeStoreErr(c, err, "create failed")
		return
	}
	h.recordAudit(c, "CreateReportSchedule", store.AuditDetail("report-schedule", s.ID, "created"))
	c.JSON(http.StatusCreated, s)
}

func (h *API) DeleteReportSchedule(c *gin.Context) {
	h.deleteEntity(c, "report-schedule", h.Repo.DeleteReportSchedule)
}
