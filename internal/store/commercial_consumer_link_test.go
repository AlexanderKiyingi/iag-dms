package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/iag/dms/backend/db"
	internaldb "github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/migrate"
)

func TestJoinHintSkipsBlanks(t *testing.T) {
	if got := joinHint("Deal DL-0001 won", "Acme", " ", "1200 UGX"); got != "Deal DL-0001 won · Acme · 1200 UGX" {
		t.Fatalf("got %q", got)
	}
	if got := joinHint("Deal won"); got != "Deal won" {
		t.Fatalf("got %q", got)
	}
}

// crm.outlet.synced fills crm_ref once; CRM repeats it on every bridge sync,
// and a repeat must neither write nor raise another signal. Signal text names
// the outlet, never an id.
func TestCRMOutletSyncedLinksOnceAndQuietly(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := internaldb.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO dms_distributors (id, name) VALUES ('D-LINK','Link') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("distributor: %v", err)
	}
	sfx := fmt.Sprint(time.Now().UnixNano())
	outlet := "OUT-LINK-" + sfx
	if _, err := pool.Exec(ctx, `INSERT INTO dms_outlets (id, name, channel, distributor_id)
		VALUES ($1, 'Corner Shop', 'Kiosk', 'D-LINK')`, outlet); err != nil {
		t.Fatalf("outlet: %v", err)
	}
	r := New(pool)
	crmRef := "6f1c0d2e-0000-4000-8000-" + fmt.Sprintf("%012d", time.Now().UnixNano()%1e12)
	apply := func(eventID string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"dms_ref": outlet, "crm_ref": crmRef, "name": "Corner Shop"})
		if err := r.ApplyCommercialEvent(ctx, eventID, "crm.outlet.synced", raw); err != nil {
			t.Fatalf("apply %s: %v", eventID, err)
		}
	}
	signals := func() (n int, hint string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*), COALESCE(max(action_hint),'') FROM dms_signals
			WHERE entity_id = $1 AND signal_type = 'outlet.synced'`, outlet).Scan(&n, &hint); err != nil {
			t.Fatalf("signals: %v", err)
		}
		return
	}

	apply("evt-a-" + sfx)
	var got string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(crm_ref,'') FROM dms_outlets WHERE id = $1`, outlet).Scan(&got); err != nil {
		t.Fatalf("read: %v", err)
	}
	if got != crmRef {
		t.Fatalf("crm_ref = %q, want %q", got, crmRef)
	}
	n, hint := signals()
	if n != 1 || hint != "Outlet Corner Shop linked to its CRM record" {
		t.Fatalf("after first event: %d signals, hint %q", n, hint)
	}

	apply("evt-b-" + sfx) // next sync, new event id, same link
	if n, _ := signals(); n != 1 {
		t.Fatalf("repeat raised another signal: %d", n)
	}

	// An outlet DMS does not have is ignored, not an error to retry.
	raw, _ := json.Marshal(map[string]any{"dms_ref": "OUT-MISSING-" + sfx, "crm_ref": crmRef})
	if err := r.ApplyCommercialEvent(ctx, "evt-c-"+sfx, "crm.outlet.synced", raw); err != nil {
		t.Fatalf("unknown outlet: %v", err)
	}
}

// The deal-won hint names the deal by number and never by the CRM id.
func TestCRMDealWonHintUsesDealNumber(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := internaldb.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	r := New(pool)
	dealID := "7a2b0000-0000-4000-8000-" + fmt.Sprintf("%012d", time.Now().UnixNano()%1e12)
	raw, _ := json.Marshal(map[string]any{
		"deal_id": dealID, "deal_ref": "DL-0042", "account": "Acme Traders", "amount": 1500000, "currency": "UGX",
	})
	if err := r.ApplyCommercialEvent(ctx, "evt-won-"+dealID, "crm.deal.won", raw); err != nil {
		t.Fatalf("apply: %v", err)
	}
	var hint string
	if err := pool.QueryRow(ctx, `SELECT action_hint FROM dms_signals WHERE entity_id = $1`, dealID).Scan(&hint); err != nil {
		t.Fatalf("read: %v", err)
	}
	if hint != "Deal DL-0042 won · Acme Traders · 1500000 UGX" {
		t.Fatalf("hint = %q", hint)
	}
}
