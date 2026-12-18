package migrate

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// scratchDB gives a live test a brand-new, empty database of its own on the
// server DMS_TEST_DSN points at, and drops it when the test ends.
//
// The live tests here rewrite the migration ledger on purpose: they stamp a
// wrong checksum, or delete a row, to see how Up and Pending react. Doing that
// in the shared test database left it broken for every test that ran after
// (their migrate step failed on the bogus checksum), and the tests themselves
// only passed on a database nobody had used yet. A throwaway database keeps
// both problems away, and t.Cleanup still drops it if the test fails midway.
//
// The DSN's role needs CREATEDB. Skips when DMS_TEST_DSN is not set.
func scratchDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	name := fmt.Sprintf("dms_migrate_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatalf("create scratch database (the DMS_TEST_DSN role needs CREATEDB): %v", err)
	}
	t.Cleanup(func() {
		defer admin.Close(ctx)
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database %s: %v", name, err)
		}
	})

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse DMS_TEST_DSN: %v", err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to scratch database: %v", err)
	}
	t.Cleanup(pool.Close) // runs before the drop above (cleanups are LIFO)
	return pool
}
