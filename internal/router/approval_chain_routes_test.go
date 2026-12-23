package router

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/alvor-technologies/iag-platform-go/approvalchain/chainstore"
	"github.com/iag/dms/backend/internal/approvals"
	"github.com/iag/dms/backend/internal/config"
	"github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/store"
)

// The shared chain routes mount beside the existing ones without a gin clash,
// and only with the switch on.
func TestApprovalChainRoutesMount(t *testing.T) {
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
	var cs *chainstore.Store
	if cs, err = approvals.NewStore(ctx, pool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, tbl := range []string{"approval_chain_changes", "approval_chain_desks", "approval_chains"} {
			_, _ = pool.Exec(context.Background(), "DELETE FROM "+tbl+" WHERE service = $1", approvals.ServiceName)
		}
	})
	registered := map[string]bool{}
	for _, rt := range New(Options{Cfg: config.Config{}, Repo: store.New(pool), Chains: cs}).Routes() {
		registered[rt.Method+" "+rt.Path] = true
	}
	for _, want := range []string{
		"GET /v1/approval-chains", "GET /v1/approval-chains/:chain",
		"GET /v1/admin/approval-chains", "PUT /v1/admin/approval-chains/:chain",
		"POST /v1/admin/approval-chains/:chain/confirm", "GET /v1/admin/approval-chains/:chain/history",
		"DELETE /v1/admin/approval-chains/:chain/draft", "POST /v1/admin/approval-chains/reload",
		"POST /v1/pricing/templates/:id/approve",
	} {
		if !registered[want] {
			t.Errorf("route not registered: %s", want)
		}
	}
	for _, rt := range New(Options{Cfg: config.Config{}, Repo: store.New(pool)}).Routes() {
		if strings.Contains(rt.Path, "approval-chains") {
			t.Errorf("mounted with the switch off: %s %s", rt.Method, rt.Path)
		}
	}
}
