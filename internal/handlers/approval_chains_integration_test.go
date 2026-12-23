package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvor-technologies/iag-platform-go/approvalchain/chainstore"
	"github.com/alvor-technologies/iag-platform-go/authclient"
	"github.com/iag/dms/backend/internal/approvals"
	"github.com/iag/dms/backend/internal/ctxkeys"
	"github.com/iag/dms/backend/internal/db"
)

func chainsEnv(t *testing.T) *chainstore.Store {
	t.Helper()
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	clean := func(p *pgxpool.Pool) {
		for _, tbl := range []string{"approval_chain_changes", "approval_chain_desks", "approval_chains"} {
			_, _ = p.Exec(context.Background(), "DELETE FROM "+tbl+" WHERE service = $1", approvals.ServiceName)
		}
	}
	clean(pool)
	cs, err := approvals.NewStore(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clean(pool) })
	return cs
}

func caller(perms ...string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	c.Set(ctxkeys.Claims, &authclient.Claims{Email: "u@x.test", Permissions: perms})
	return c, w
}

// The seeded pricing chain holds exactly what the code holds today: the
// permission dms.manage_pricing, and nothing else.
func TestIntegration_SeededPricingChainIsThePermission(t *testing.T) {
	cs := chainsEnv(t)
	h := &API{Chains: cs}

	c, _ := caller("dms.manage_pricing")
	if h.pricingApprovalDenied(c) {
		t.Fatal("a holder of dms.manage_pricing was refused")
	}
	c, w := caller("dms.view_finance")
	if !h.pricingApprovalDenied(c) || w.Code != http.StatusForbidden {
		t.Fatalf("a caller without it was let through (%d)", w.Code)
	}
	// Off: nothing is checked here (the route's own permission check stays).
	c, _ = caller("dms.view_finance")
	if (&API{}).pricingApprovalDenied(c) {
		t.Fatal("the switch off must not add a check")
	}
}

// Editing the desk's holders through the store re-routes the next approval.
func TestIntegration_EditedPricingDeskChangesWhoApproves(t *testing.T) {
	cs := chainsEnv(t)
	ctx := context.Background()
	def, err := cs.ActiveOne(ctx, approvals.ChainPricing)
	if err != nil {
		t.Fatal(err)
	}
	def.Desks[0].Groups = []string{"dms-pricing-board"}
	def.Desks[0].RolePatterns = nil
	if _, err := cs.Draft(ctx, approvals.ChainPricing, def, "a@x.test", "board only"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Confirm(ctx, approvals.ChainPricing, "a@x.test", "", false); err != nil {
		t.Fatal(err)
	}
	h := &API{Chains: cs}
	c, _ := caller("dms.manage_pricing")
	if !h.pricingApprovalDenied(c) {
		t.Fatal("holding the permission alone should no longer be enough")
	}
	c, _ = caller("dms.manage_pricing")
	c.Set(ctxkeys.Claims, &authclient.Claims{Email: "b@x.test", Groups: []string{"dms-pricing-board"}, Permissions: []string{"dms.manage_pricing"}})
	if h.pricingApprovalDenied(c) {
		t.Fatal("a member of the board was refused")
	}
}
