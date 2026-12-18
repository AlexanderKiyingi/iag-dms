package migrate

import (
	"context"
	"testing"

	dmsdb "github.com/iag/dms/backend/db"
)

// Pending lists every migration on an empty database and none once Up ran.
// Runs in a scratch database of its own (see scratchDB), so it always starts
// from an empty one and the ledger row it deletes never touches the shared one.
func TestPendingLive(t *testing.T) {
	ctx := context.Background()
	pool := scratchDB(t)

	if _, err := Pending(ctx, pool, dmsdb.Migrations()); err == nil {
		t.Fatal("no ledger yet: want an error, so the API refuses to serve")
	}
	if _, err := Up(ctx, pool, dmsdb.Migrations()); err != nil {
		t.Fatal(err)
	}
	pending, err := Pending(ctx, pool, dmsdb.Migrations())
	if err != nil || len(pending) != 0 {
		t.Fatalf("after Up: pending %v, err %v", pending, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM dms.schema_migrations WHERE version = '0013_van_load_fleet_trip'`); err != nil {
		t.Fatal(err)
	}
	pending, err = Pending(ctx, pool, dmsdb.Migrations())
	if err != nil || len(pending) != 1 || pending[0] != "0013_van_load_fleet_trip" {
		t.Fatalf("one missing: pending %v, err %v", pending, err)
	}
}
