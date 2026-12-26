package store_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iag/dms/backend/db"
	"github.com/iag/dms/backend/internal/migrate"
	"github.com/iag/dms/backend/internal/store"
)

func strp(s string) *string { return &s }

// Runs the beat writes against real Postgres. Skipped unless
// DMS_TEST_DATABASE_URL names an empty, throwaway database.
func TestBeatWritesPostgres(t *testing.T) {
	url := os.Getenv("DMS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("DMS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := store.New(pool)

	if _, err := pool.Exec(ctx, `INSERT INTO dms_field_reps (id, name) VALUES ('FF-T1', 'Aisha') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	b, err := repo.CreateBeat(store.BeatInput{Name: strp("Nakawa Tuesday"), RepID: strp("FF-T1")})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if b.RepName != "Aisha" || b.Status != "planned" {
		t.Fatalf("create: %+v", b)
	}
	got, err := repo.UpdateBeat(b.ID, store.BeatInput{Status: strp("active")})
	if err != nil || got.Name != "Nakawa Tuesday" || got.RepID != "FF-T1" || got.Status != "active" {
		t.Fatalf("update: %+v %v", got, err)
	}
	read, err := repo.GetBeat(b.ID)
	if err != nil || read.Status != "active" || read.RepName != "Aisha" {
		t.Fatalf("read back: %+v %v", read, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE dms_field_reps SET beat_id=$1 WHERE id='FF-T1'`, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteBeat(b.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("delete in use: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE dms_field_reps SET beat_id='' WHERE id='FF-T1'`); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteBeat(b.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.GetBeat(b.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
