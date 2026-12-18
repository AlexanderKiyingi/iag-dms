package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iag/dms/backend/db"
	dmsdb "github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/migrate"
	"github.com/iag/dms/backend/internal/models"
)

// failingRow / failingQuerier stand in for a database whose counter upsert fails.
type failingRow struct{ err error }

func (r failingRow) Scan(...any) error { return r.err }

type failingQuerier struct{ err error }

func (q failingQuerier) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, q.err
}

func (q failingQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	return failingRow{q.err}
}

// A counter failure is returned, never replaced by a made-up "<prefix>-<hex>" id.
func TestNextIDCounterFailureIsAnError(t *testing.T) {
	boom := errors.New("counter table unreachable")
	id, err := pgNextIDOn(context.Background(), failingQuerier{boom}, "SO")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
	if id != "" {
		t.Fatalf("id = %q, want empty (no fallback id)", id)
	}
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := dmsdb.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

// With the counter table gone, every create that mints a readable id fails
// and saves nothing, instead of saving a record under a random id.
func TestCountedCreatesFailWhenCounterFails(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)
	if _, err := pool.Exec(ctx, `ALTER TABLE dms_id_counters RENAME TO dms_id_counters_offline`); err != nil {
		t.Fatalf("take counter offline: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `ALTER TABLE dms_id_counters_offline RENAME TO dms_id_counters`); err != nil {
			t.Fatalf("restore counter: %v", err)
		}
	})
	countBefore := func(table string) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM `+table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	claims, promos, dispatches, loads := countBefore("dms_claims"), countBefore("dms_promotions"), countBefore("dms_dispatches"), countBefore("dms_van_loads")

	cases := map[string]func() (string, error){
		"claim": func() (string, error) {
			c, err := r.CreateClaim(models.ClaimInput{OutletID: "OUT-X", Type: "damage", AmountUGX: 1})
			return c.ID, err
		},
		"promotion": func() (string, error) {
			p, err := r.CreatePromotion(models.PromotionInput{Name: "Promo"})
			return p.ID, err
		},
		"dispatch": func() (string, error) {
			d, err := r.CreateDispatch(models.DispatchInput{TruckID: "UBK 1", OrderIDs: []string{"SO-X"}})
			return d.ID, err
		},
		"van load (document table)": func() (string, error) {
			l, err := r.CreateVanLoad(models.VanLoad{VehicleID: "UBK 1", ItemID: "SKU-1", Quantity: 1})
			return l.ID, err
		},
	}
	for name, create := range cases {
		id, err := create()
		if err == nil {
			t.Errorf("%s: saved as %q with the counter offline; want an error", name, id)
			continue
		}
		if !strings.Contains(err.Error(), "id") {
			t.Errorf("%s: error %q does not say the id failed", name, err)
		}
	}
	if countBefore("dms_claims") != claims || countBefore("dms_promotions") != promos ||
		countBefore("dms_dispatches") != dispatches || countBefore("dms_van_loads") != loads {
		t.Fatal("a create saved a row although its id could not be minted")
	}
}

// A dispatch whose order link fails is not saved at all (and says so),
// rather than reporting success with a dispatch that is missing its orders.
func TestCreateDispatchFailedOrderLinkIsAnErrorAndSavesNothing(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)
	truck := fmt.Sprintf("TRK-%d", time.Now().UnixNano())
	_, err := r.CreateDispatch(models.DispatchInput{TruckID: truck, OrderIDs: []string{"SO-DOES-NOT-EXIST"}})
	if err == nil {
		t.Fatal("dispatch with an unknown order reported success")
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM dms_dispatches WHERE truck_id = $1`, truck).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d dispatch rows left behind by a failed create", n)
	}
}

// An order whose insert fails (here: an outlet that does not exist) is an
// error, not a 200 with an order that was never saved.
func TestCreateOrderFailedInsertIsAnError(t *testing.T) {
	pool := testPool(t)
	r := New(pool)
	o, err := r.CreateOrder(models.OrderInput{OutletID: "OUT-DOES-NOT-EXIST", DistributorID: "D-NOPE", AmountUGX: 1000})
	if err == nil {
		t.Fatalf("order %q reported saved; want an error", o.ID)
	}
	if _, gerr := r.GetOrder(o.ID); o.ID != "" && !errors.Is(gerr, ErrNotFound) {
		t.Fatalf("order %q exists after a failed create", o.ID)
	}
}
