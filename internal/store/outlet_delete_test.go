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

func newOutlet(t *testing.T, r *Repository, name string) models.Outlet {
	t.Helper()
	o, err := r.CreateOutlet(models.OutletInput{
		Name: name, Channel: "Kiosk", DistributorID: "D-001", BeatID: "BT-01", Lat: 0.31, Lng: 32.58,
	})
	if err != nil {
		t.Fatalf("create outlet: %v", err)
	}
	return o
}

// An outlet that has traded is set inactive, not deleted; one created by
// mistake still deletes.
func TestDeleteOutletRefusesOutletWithOrders(t *testing.T) {
	r := outletRepo()
	used := newOutlet(t, r, "Busy Shop")
	r.CreateOrder(models.OrderInput{OutletID: used.ID, DistributorID: "D-001", AmountUGX: 1000})

	err := r.DeleteOutlet(used.ID)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("delete outlet with an order: got %v, want ErrConflict", err)
	}
	if !strings.Contains(err.Error(), "This outlet has 1 order; set its status to inactive instead of deleting it") {
		t.Fatalf("message = %q", err.Error())
	}

	mistake := newOutlet(t, r, "Typo Shop")
	if err := r.DeleteOutlet(mistake.ID); err != nil {
		t.Fatalf("delete unused outlet: %v", err)
	}
}

func TestOutletDeleteRefusalWording(t *testing.T) {
	for _, c := range []struct {
		used []string
		crm  bool
		want string
	}{
		{nil, false, ""},
		{nil, true, "This outlet is linked to a CRM customer; set its status to inactive instead of deleting it"},
		{[]string{"2 orders", "1 claim"}, true, "This outlet has 2 orders and 1 claim and is linked to a CRM customer; set its status to inactive instead of deleting it"},
	} {
		if got := outletDeleteRefusal(c.used, c.crm); got != c.want {
			t.Errorf("%v/%v: got %q, want %q", c.used, c.crm, got, c.want)
		}
	}
}

// Postgres path: secondary-sales rows (no foreign key) and the CRM link both
// block the delete.
func TestDeleteOutletPostgresGuards(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `INSERT INTO dms_distributors (id, name) VALUES ('D-DEL','Del') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("distributor: %v", err)
	}
	ins := func(id, crm string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO dms_outlets (id, name, channel, distributor_id, crm_ref)
			VALUES ($1, $1, 'Kiosk', 'D-DEL', NULLIF($2,''))`, id, crm); err != nil {
			t.Fatalf("outlet %s: %v", id, err)
		}
	}
	sfx := fmt.Sprint(time.Now().UnixNano())
	sec, crm, free := "OUT-DEL-SEC-"+sfx, "OUT-DEL-CRM-"+sfx, "OUT-DEL-FREE-"+sfx
	ins(sec, "")
	ins(crm, "6f1c0d2e-0000-4000-8000-000000000001")
	ins(free, "")
	if _, err := pool.Exec(ctx, `INSERT INTO dms_collections (id, outlet_id) VALUES ($1, $2)`, "COL-"+sfx, sec); err != nil {
		t.Fatalf("collection: %v", err)
	}
	r := New(pool)

	err = r.DeleteOutlet(sec)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "has 1 collection;") {
		t.Fatalf("outlet with a collection: got %v", err)
	}
	err = r.DeleteOutlet(crm)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "linked to a CRM customer") {
		t.Fatalf("CRM-linked outlet: got %v", err)
	}
	if err := r.DeleteOutlet(free); err != nil {
		t.Fatalf("unused outlet: %v", err)
	}
	if err := r.DeleteOutlet(free); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: got %v, want ErrNotFound", err)
	}
}
