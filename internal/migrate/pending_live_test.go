package migrate_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dmsdb "github.com/iag/dms/backend/db"
	"github.com/iag/dms/backend/internal/migrate"
)

// Pending lists every migration on an empty database and none once Up ran.
// Needs DMS_TEST_FRESH_DSN pointing at a database with no dms schema yet.
func TestPendingLive(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_FRESH_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_FRESH_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if _, err := migrate.Pending(ctx, pool, dmsdb.Migrations()); err == nil {
		t.Fatal("no ledger yet: want an error, so the API refuses to serve")
	}
	if _, err := migrate.Up(ctx, pool, dmsdb.Migrations()); err != nil {
		t.Fatal(err)
	}
	pending, err := migrate.Pending(ctx, pool, dmsdb.Migrations())
	if err != nil || len(pending) != 0 {
		t.Fatalf("after Up: pending %v, err %v", pending, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM dms.schema_migrations WHERE version = '0013_van_load_fleet_trip'`); err != nil {
		t.Fatal(err)
	}
	pending, err = migrate.Pending(ctx, pool, dmsdb.Migrations())
	if err != nil || len(pending) != 1 || pending[0] != "0013_van_load_fleet_trip" {
		t.Fatalf("one missing: pending %v, err %v", pending, err)
	}
}
