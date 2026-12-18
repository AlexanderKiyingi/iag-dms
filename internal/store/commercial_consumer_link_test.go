package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestJoinHintSkipsBlanks(t *testing.T) {
	if got := joinHint("Deal DL-0001 won", "Acme", " ", "1200 UGX"); got != "Deal DL-0001 won · Acme · 1200 UGX" {
		t.Fatalf("got %q", got)
	}
	if got := joinHint("Deal won"); got != "Deal won" {
		t.Fatalf("got %q", got)
	}
}

// crm.outlet.synced fills crm_ref once; CRM repeats it on a relink, and a
// repeat must neither write, raise another signal, nor report a change. Signal text names
// the outlet, never an id.
func TestCRMOutletSyncedLinksOnceAndQuietly(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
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
	apply := func(eventID string) bool {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"dms_ref": outlet, "crm_ref": crmRef, "name": "Corner Shop"})
		changed, err := r.ApplyCommercialEvent(ctx, eventID, "crm.outlet.synced", raw)
		if err != nil {
			t.Fatalf("apply %s: %v", eventID, err)
		}
		return changed
	}
	signals := func() (n int, hint string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*), COALESCE(max(action_hint),'') FROM dms_signals
			WHERE entity_id = $1 AND signal_type = 'outlet.synced'`, outlet).Scan(&n, &hint); err != nil {
			t.Fatalf("signals: %v", err)
		}
		return
	}

	if !apply("evt-a-" + sfx) {
		t.Fatal("first link reported no change")
	}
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

	if apply("evt-b-" + sfx) { // a relink: new event id, same link
		t.Fatal("repeat reported a change, so the consumer would audit it")
	}
	if n, _ := signals(); n != 1 {
		t.Fatalf("repeat raised another signal: %d", n)
	}

	// An outlet DMS does not have is ignored, not an error to retry.
	raw, _ := json.Marshal(map[string]any{"dms_ref": "OUT-MISSING-" + sfx, "crm_ref": crmRef})
	if changed, err := r.ApplyCommercialEvent(ctx, "evt-c-"+sfx, "crm.outlet.synced", raw); err != nil || changed {
		t.Fatalf("unknown outlet: changed=%v err=%v", changed, err)
	}
}

// The deal-won hint names the deal by number and never by the CRM id.
func TestCRMDealWonHintUsesDealNumber(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	r := New(pool)
	dealID := "7a2b0000-0000-4000-8000-" + fmt.Sprintf("%012d", time.Now().UnixNano()%1e12)
	raw, _ := json.Marshal(map[string]any{
		"deal_id": dealID, "deal_ref": "DL-0042", "account": "Acme Traders", "amount": 1500000, "currency": "UGX",
	})
	if _, err := r.ApplyCommercialEvent(ctx, "evt-won-"+dealID, "crm.deal.won", raw); err != nil {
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
