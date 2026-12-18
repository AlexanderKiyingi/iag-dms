package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iag/dms/backend/db"
	"github.com/iag/dms/backend/internal/migrate"
	"github.com/iag/dms/backend/internal/models"
)

func tripLoad(t *testing.T, r *Repository, van, trip string) models.VanLoad {
	t.Helper()
	l, err := r.CreateVanLoad(models.VanLoad{Date: "2026-12-18", VehicleID: van, ItemID: "SKU-1", Quantity: 5, FleetTripRef: trip})
	if err != nil {
		t.Fatalf("create van load: %v", err)
	}
	return l
}

func checkTripFilterAndMerge(t *testing.T, r *Repository, sfx string) {
	t.Helper()
	tripA, tripB := "trip-a-"+sfx, "trip-b-"+sfx
	a := tripLoad(t, r, "UBK 1"+sfx, tripA)
	b := tripLoad(t, r, "UBK 2"+sfx, "")
	if a.FleetTripRef != tripA {
		t.Fatalf("created ref = %q", a.FleetTripRef)
	}

	got, total := r.ListVanLoads(VanLoadTripFilter(DocFilter{}, tripA))
	if total != 1 || got[0].ID != a.ID {
		t.Fatalf("filter by trip: %d rows %+v", total, got)
	}
	if _, total := r.ListVanLoads(VanLoadTripFilter(DocFilter{}, "nope-"+sfx)); total != 0 {
		t.Fatalf("unknown trip matched %d rows", total)
	}
	// Filter combines with the others.
	if _, total := r.ListVanLoads(VanLoadTripFilter(DocFilter{Status: "returned"}, tripA)); total != 0 {
		t.Fatalf("status+trip matched %d rows", total)
	}

	// An edit that does not send the ref keeps it.
	edit := a
	edit.FleetTripRef = ""
	edit.Notes = "edited"
	upd, err := r.UpdateVanLoad(a.ID, edit, false)
	if err != nil || upd.FleetTripRef != tripA {
		t.Fatalf("edit without ref: %v %q", err, upd.FleetTripRef)
	}
	if got, _ := r.GetVanLoad(a.ID); got.FleetTripRef != tripA || got.Notes != "edited" {
		t.Fatalf("stored after edit: %+v", got)
	}

	// Sending a ref sets it; the filter follows.
	edit = b
	edit.FleetTripRef = tripB
	if _, err := r.UpdateVanLoad(b.ID, edit, true); err != nil {
		t.Fatal(err)
	}
	if got, total := r.ListVanLoads(VanLoadTripFilter(DocFilter{}, tripB)); total != 1 || got[0].ID != b.ID {
		t.Fatalf("filter after set: %d %+v", total, got)
	}

	// Sending it empty clears it.
	edit = a
	edit.FleetTripRef = ""
	if upd, err := r.UpdateVanLoad(a.ID, edit, true); err != nil || upd.FleetTripRef != "" {
		t.Fatalf("clear: %v %q", err, upd.FleetTripRef)
	}
	if _, total := r.ListVanLoads(VanLoadTripFilter(DocFilter{}, tripA)); total != 0 {
		t.Fatalf("cleared ref still matched %d rows", total)
	}
}

func TestVanLoadFleetTripFilterAndMerge(t *testing.T) {
	r, _, _ := deskRepo(t)
	checkTripFilterAndMerge(t, r, "mem")
}

func TestVanLoadFleetTripRefLength(t *testing.T) {
	r, _, _ := deskRepo(t)
	_, err := r.CreateVanLoad(models.VanLoad{VehicleID: "UBK 1", Quantity: 1, FleetTripRef: strings.Repeat("x", 65)})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("65 chars: got %v, want ErrInvalidInput", err)
	}
	l, err := r.CreateVanLoad(models.VanLoad{VehicleID: "UBK 1", Quantity: 1, FleetTripRef: "  " + strings.Repeat("x", 64) + " "})
	if err != nil || l.FleetTripRef != strings.Repeat("x", 64) {
		t.Fatalf("64 chars: %v %q", err, l.FleetTripRef)
	}
}

func TestVanLoadTripFilterBlankIsNoFilter(t *testing.T) {
	if f := VanLoadTripFilter(DocFilter{Status: "loaded"}, "  "); f.Extra != nil || f.Status != "loaded" {
		t.Fatalf("blank ref changed filter: %+v", f)
	}
}

// Postgres path: the fleet_trip_ref column is written on insert/update and the
// list filter reads it.
func TestVanLoadFleetTripPostgres(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	r := New(pool)
	sfx := fmt.Sprint(time.Now().UnixNano())
	checkTripFilterAndMerge(t, r, sfx)

	var col string
	if err := pool.QueryRow(ctx, `SELECT fleet_trip_ref FROM dms_van_loads WHERE doc->>'fleetTripRef' = $1`, "trip-b-"+sfx).Scan(&col); err != nil || col != "trip-b-"+sfx {
		t.Fatalf("column not written: %v %q", err, col)
	}
}
