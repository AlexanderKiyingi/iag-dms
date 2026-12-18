package handlers

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/iag/dms/backend/db"
	dmsdb "github.com/iag/dms/backend/internal/db"
	"github.com/iag/dms/backend/internal/migrate"
	"github.com/iag/dms/backend/internal/store"
)

// A failed order insert reaches the caller as a 500 with the generic message,
// not a 201 for an order that was never saved, and no database detail leaks.
func TestCreateOrderDBFailureIs500WithoutDetail(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := dmsdb.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	api := &API{Repo: store.New(pool)}
	w := vanCall(api, http.MethodPost, "/v1/orders", "",
		`{"outletId":"OUT-DOES-NOT-EXIST","distributorId":"D-NOPE","amountUgx":1000}`, (*API).CreateOrder)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d (%s), want 500", w.Code, w.Body.String())
	}
	body := strings.ToLower(w.Body.String())
	for _, leak := range []string{"violates", "foreign key", "sqlstate", "dms_orders"} {
		if strings.Contains(body, leak) {
			t.Fatalf("response leaks database detail %q: %s", leak, w.Body.String())
		}
	}
}

// A list, a dashboard and the finance summary whose table cannot be read
// answer 500 with the generic message — not an empty 200 that looks like
// "no records" — and no database detail leaks into the body.
func TestReadFailureIs500WithoutDetail(t *testing.T) {
	dsn := os.Getenv("DMS_TEST_DSN")
	if dsn == "" {
		t.Skip("DMS_TEST_DSN not set")
	}
	ctx := context.Background()
	pool, err := dmsdb.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if _, err := migrate.Up(ctx, pool, db.Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, table := range []string{"dms_outlets", "dms_invoices"} {
		if _, err := pool.Exec(ctx, `ALTER TABLE `+table+` RENAME TO `+table+`_offline`); err != nil {
			t.Fatalf("take %s offline: %v", table, err)
		}
		defer func(table string) {
			if _, err := pool.Exec(ctx, `ALTER TABLE `+table+`_offline RENAME TO `+table); err != nil {
				t.Errorf("restore %s: %v", table, err)
			}
		}(table)
	}
	api := &API{Repo: store.New(pool)}
	for _, tc := range []struct {
		name string
		h    func(*API, *gin.Context)
	}{
		{"ListOutlets", (*API).ListOutlets},
		{"OutletStats", (*API).OutletStats},
		{"Overview", (*API).Overview},
		{"FinanceSummary", (*API).FinanceSummary},
		{"ListInvoices", (*API).ListInvoices},
	} {
		w := vanCall(api, http.MethodGet, "/v1/x", "", "", tc.h)
		if w.Code != http.StatusInternalServerError {
			t.Errorf("%s: status = %d (%s), want 500", tc.name, w.Code, w.Body.String())
			continue
		}
		body := strings.ToLower(w.Body.String())
		for _, leak := range []string{"does not exist", "relation", "sqlstate", "dms_", "select"} {
			if strings.Contains(body, leak) {
				t.Errorf("%s: response leaks database detail %q: %s", tc.name, leak, w.Body.String())
			}
		}
	}
}
