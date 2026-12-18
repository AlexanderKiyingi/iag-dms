package handlers

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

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
