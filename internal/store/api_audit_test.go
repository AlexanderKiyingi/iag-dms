package store

import (
	"context"
	"os"
	"testing"
	"time"

	dmsdb "github.com/iag/dms/backend/db"
	"github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/migrate"
)

// Rows queued by LogAPIRequest reach dms_api_audit by Close at the latest,
// stamped with the request time rather than the flush time.
//
// Runs only with DMS_TEST_DSN set, and needs it already migrated (it does not
// migrate itself: internal/migrate's TestChecksumHealLive leaves a bogus
// checksum in the ledger on that database, so a later Up would fail):
//
//	DMS_TEST_DSN=... go test ./internal/store -run APIRequest
func TestLogAPIRequestIsBatchedAndFlushedOnClose(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// CI hands over an empty database; migrate.Up is idempotent and locked.
	// TestChecksumHealLive (internal/migrate, possibly running in parallel on
	// the same database) plants a bogus ledger checksum, which makes a later
	// Up refuse. That is fine as long as the table this test needs exists.
	if _, err := migrate.Up(ctx, pool, dmsdb.Migrations()); err != nil {
		var exists bool
		_ = pool.QueryRow(ctx, `SELECT to_regclass('dms_api_audit') IS NOT NULL`).Scan(&exists)
		if !exists {
			t.Fatalf("migrate: %v", err)
		}
	}

	marker := "/__audit_batch_probe/" + time.Now().Format("150405.000000")
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM dms_api_audit WHERE path = $1`, marker) })

	r := New(pool)
	before := time.Now().Add(-time.Second)
	for i := 0; i < 250; i++ {
		if err := r.LogAPIRequest(ctx, "GET", marker, 200, "probe", i, "10.0.0.1"); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Close(ctx); err != nil {
		t.Fatal(err)
	}

	var n int
	var oldest time.Time
	if err := pool.QueryRow(ctx,
		`SELECT count(*), min(logged_at) FROM dms_api_audit WHERE path = $1`, marker,
	).Scan(&n, &oldest); err != nil {
		t.Fatal(err)
	}
	if n != 250 {
		t.Fatalf("rows after Close = %d, want 250", n)
	}
	if oldest.Before(before) {
		t.Fatalf("logged_at %v predates the requests (%v)", oldest, before)
	}
}

// Memory mode has no writer: LogAPIRequest keeps rows in memory and Close is
// a no-op, as is Close on a nil repository.
func TestMemoryRepositoryAuditCloseIsInert(t *testing.T) {
	ctx := context.Background()
	r := New(nil)
	if err := r.LogAPIRequest(ctx, "GET", "/x", 200, "", 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, total, err := r.ListAPIAuditLogs(ctx, 10); err != nil || total != 1 {
		t.Fatalf("memory audit rows = %d, err %v; want 1", total, err)
	}
	if err := r.Close(ctx); err != nil {
		t.Fatal(err)
	}
	var nilRepo *Repository
	if err := nilRepo.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
