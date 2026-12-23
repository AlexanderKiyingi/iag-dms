package handlers

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/alvor-technologies/iag-platform-go/apierr"
	"github.com/alvor-technologies/iag-platform-go/approvalchain"
	"github.com/alvor-technologies/iag-platform-go/approvalchain/chainhttp"
	"github.com/iag/dms/backend/internal/approvals"
	"github.com/iag/dms/backend/internal/auth"
	"github.com/iag/dms/backend/internal/middleware"
)

// Permissions of the stored approval chains (APPROVAL_CHAINS_FROM_DB).
const (
	// PermManageApprovalChains edits DMS's chains.
	PermManageApprovalChains = "dms.manage_approval_chains"
	// PermConfirmMoneyApprovalChains confirms a change to a chain that moves
	// money. The pricing chain does not; the admin routes still ask.
	PermConfirmMoneyApprovalChains = "finance.confirm_money_approval_chains"
)

func callerEmail(c *gin.Context) string {
	if cl, ok := middleware.Claims(c); ok && cl != nil {
		return strings.TrimSpace(cl.Email)
	}
	return ""
}

// MountApprovalChains serves the stored chains: read routes to any signed-in
// user, admin routes to PermManageApprovalChains. Nothing mounts while off.
func (h *API) MountApprovalChains(v1 *gin.RouterGroup) {
	if h.Chains == nil {
		return
	}
	hs := &chainhttp.Handlers{
		Store:   h.Chains,
		ActorID: callerEmail,
		MayConfirmMoney: func(c *gin.Context) bool {
			return auth.HasPerm(c, PermConfirmMoneyApprovalChains)
		},
	}
	hs.MountRead(v1.Group("", signedIn()))
	hs.MountAdmin(v1.Group("", auth.RequirePerm(PermManageApprovalChains)))
}

func signedIn() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := middleware.Claims(c); !ok {
			apierr.Unauthorized(c, "authentication required")
			return
		}
		c.Next()
	}
}

// chainActor is the caller as the engine sees them. A call with no claims is
// not narrowed (the route's own permission check has already run).
func chainActor(c *gin.Context) approvalchain.Actor {
	claims, ok := middleware.Claims(c)
	if !ok || claims == nil {
		return approvalchain.Actor{ID: "system", Admin: true}
	}
	return approvalchain.Actor{
		ID:      strings.TrimSpace(claims.Email),
		Roles:   []string{"authenticated"},
		Groups:  claims.Groups,
		Admin:   claims.IsSuperuser,
		HasPerm: func(code string) bool { return auth.HasPerm(c, code) },
	}
}

// pricingApprovalDenied runs the pricing chain for one approval. True means it
// answered (403, or 500 when the chain cannot be read).
func (h *API) pricingApprovalDenied(c *gin.Context) bool {
	if h.Chains == nil {
		return false
	}
	_, err := approvals.Decide(c.Request.Context(), h.Chains, approvals.ChainPricing, chainActor(c), approvalchain.Options{}, "")
	if err == nil {
		return false
	}
	if approvals.IsDenied(err) {
		apierr.Forbidden(c, "you do not hold the desk that approves pricing templates")
		return true
	}
	apierr.JSONStatus(c, 500, "approval chain unavailable")
	return true
}
