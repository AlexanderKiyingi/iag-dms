package store

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iag/dms/backend/internal/models"
)

// takeOffline renames a table away for the rest of the test, standing in for
// a database that cannot serve it (an outage, or a schema behind migrations).
func takeOffline(t *testing.T, pool *pgxpool.Pool, table string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `ALTER TABLE `+table+` RENAME TO `+table+`_offline`); err != nil {
		t.Fatalf("take %s offline: %v", table, err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `ALTER TABLE `+table+`_offline RENAME TO `+table); err != nil {
			t.Fatalf("restore %s: %v", table, err)
		}
	})
}

// Every read touched by the change runs cleanly against a healthy, migrated
// database, so the error paths below are not hiding a broken query.
func TestReadsSucceedOnHealthyDatabase(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)

	must := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}
	check := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Rows in every table read below, so each read scans real rows of the
	// migrated column types rather than an empty result.
	_, err := pool.Exec(ctx, `INSERT INTO dms_beats (id, name, distance_km) VALUES ('B-HEALTHY', 'Healthy beat', 12.5) ON CONFLICT (id) DO NOTHING`)
	must("beat", err)
	d, err := r.CreateDistributor(models.DistributorInput{Name: "Healthy Distributor", Region: "Kampala"})
	must("distributor", err)
	o, err := r.CreateOutlet(models.OutletInput{Name: "Healthy Outlet", Channel: "GT", DistributorID: d.ID, BeatID: "B-HEALTHY"})
	must("outlet", err)
	_, err = pool.Exec(ctx, `INSERT INTO dms_beat_outlets (beat_id, outlet_id, seq) VALUES ('B-HEALTHY', $1, 1) ON CONFLICT DO NOTHING`, o.ID)
	must("beat outlet", err)
	rep, err := r.CreateRep(models.FieldRep{Name: "Healthy Rep", BeatID: "B-HEALTHY"})
	must("rep", err)
	_, err = pool.Exec(ctx, `UPDATE dms_beats SET rep_id = $1 WHERE id = 'B-HEALTHY'`, rep.ID)
	must("beat rep", err)
	ord, err := r.CreateOrder(models.OrderInput{OutletID: o.ID, DistributorID: d.ID, RepID: rep.ID, AmountUGX: 1000})
	must("order", err)
	_, err = r.CreateInvoice(models.InvoiceInput{DistributorID: d.ID, AmountUGX: 1000, OrderID: ord.ID})
	must("invoice", err)
	_, err = r.CreateCheckIn(models.CheckInInput{RepID: rep.ID, OutletID: o.ID})
	must("check-in", err)
	_, err = r.CreateClaim(models.ClaimInput{OutletID: o.ID, Type: "damage", AmountUGX: 10})
	must("claim", err)
	_, err = r.CreatePromotion(models.PromotionInput{Name: "Healthy promo", SKU: "BG-AA-250"})
	must("promotion", err)
	_, err = r.CreateDispatch(models.DispatchInput{TruckID: "UBK 1", OrderIDs: []string{ord.ID}})
	must("dispatch", err)
	_, err = r.CreateRepTarget(models.RepTarget{RepID: rep.ID, Period: "2026-12", VolumeTarget: 10})
	must("rep target", err)

	if items, _, err := r.ListBeats(ListOpts{}); err != nil || len(items) == 0 {
		t.Errorf("ListBeats: %d items, err %v", len(items), err)
	}
	if items, _, err := r.ListDispatches(ListOpts{}); err != nil || len(items) == 0 || len(items[0].OrderIDs) == 0 {
		t.Errorf("ListDispatches: %+v, err %v", items, err)
	}
	if day, err := r.Journey(rep.ID); err != nil || len(day.Stops) == 0 {
		t.Errorf("Journey: %+v, err %v", day, err)
	}
	if s, err := r.FinanceSummary(); err != nil || s.ARBalanceUGX <= 0 {
		t.Errorf("FinanceSummary: %+v, err %v", s, err)
	}
	_, _, err = r.ListDistributors(ListOpts{})
	check("ListDistributors", err)
	_, _, err = r.ListOutlets(ListOpts{})
	check("ListOutlets", err)
	_, _, err = r.ListOrders(ListOpts{})
	check("ListOrders", err)
	_, _, err = r.ListReps(ListOpts{})
	check("ListReps", err)
	_, _, err = r.ListCheckIns(ListOpts{})
	check("ListCheckIns", err)
	_, _, err = r.ListVisitReports(ListOpts{})
	check("ListVisitReports", err)
	_, _, err = r.ListPromotions(ListOpts{})
	check("ListPromotions", err)
	_, _, err = r.ListClaims(ListOpts{})
	check("ListClaims", err)
	_, _, err = r.ListDispatches(ListOpts{})
	check("ListDispatches", err)
	_, _, err = r.ListStock(ListOpts{})
	check("ListStock", err)
	_, _, err = r.ListSKUs(ListOpts{})
	check("ListSKUs", err)
	_, _, err = r.ListInvoices(ListOpts{})
	check("ListInvoices", err)
	_, _, err = r.ListExecution(ListOpts{})
	check("ListExecution", err)
	_, err = r.ListPricing()
	check("ListPricing", err)
	_, err = r.ListReports()
	check("ListReports", err)
	_, err = r.ListPricingVersions("PRC-NONE")
	check("ListPricingVersions", err)
	_, err = r.ListReportSchedules()
	check("ListReportSchedules", err)
	_, err = r.ListJourneyAssignments("", "")
	check("ListJourneyAssignments", err)
	_, err = r.ListAttachments("", "", "")
	check("ListAttachments", err)
	_, err = r.Overview()
	check("Overview", err)
	_, err = r.OrdersBoard()
	check("OrdersBoard", err)
	_, err = r.OrdersStats()
	check("OrdersStats", err)
	_, err = r.OutletStats()
	check("OutletStats", err)
	_, err = r.RoutesStats()
	check("RoutesStats", err)
	_, err = r.CheckInStats()
	check("CheckInStats", err)
	_, err = r.KPIBoard()
	check("KPIBoard", err)
	_, err = r.Analytics()
	check("Analytics", err)
	_, err = r.Forecast("")
	check("Forecast", err)
	_, err = r.Journey("FF-NONE")
	check("Journey", err)
	_, err = r.FinanceSummary()
	check("FinanceSummary", err)
	_, err = r.Search("a", 10)
	check("Search", err)
	for _, page := range []string{"outlets", "orders", "invoices", "network", "other"} {
		_, err = r.ExportPage(page, "json")
		check("ExportPage "+page, err)
	}
	for _, kind := range []string{"distributors", "outlets", "reps", "beats", "skus"} {
		_, err = r.Lookups(ctx, kind)
		check("Lookups "+kind, err)
	}
	_, err = r.MonitoringSummaryWithBus(ctx, false)
	check("MonitoringSummary", err)
	_, err = r.ListSignals(ctx, 10)
	check("ListSignals", err)
	_, _, err = r.ListAPIAuditLogs(ctx, 10)
	check("ListAPIAuditLogs", err)
	_, _, err = r.ListAudit(ctx, 10)
	check("ListAudit", err)
	_, _, err = r.ListSecondaryInvoices(DocFilter{})
	check("ListSecondaryInvoices", err)
	_, _, err = r.ListRepTargets(DocFilter{})
	check("ListRepTargets", err)
	_, err = r.OutletOutstanding("OUT-NONE")
	check("OutletOutstanding", err)
	if _, err := r.GetSecondaryInvoice("SINV-NONE"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetSecondaryInvoice of an unknown id: err = %v, want ErrNotFound", err)
	}
}

// With the table a read needs gone, the read is an error — not an empty list,
// a zero count or a zero balance that looks like real data.
func TestReadsFailWhenTableIsUnavailable(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)

	t.Run("outlets", func(t *testing.T) {
		takeOffline(t, pool, "dms_outlets")
		if items, total, err := r.ListOutlets(ListOpts{}); err == nil {
			t.Fatalf("ListOutlets: no error (items=%d total=%d)", len(items), total)
		}
		if _, err := r.Overview(); err == nil {
			t.Fatal("Overview: no error")
		}
		if _, err := r.OutletStats(); err == nil {
			t.Fatal("OutletStats: no error")
		}
		if _, err := r.Analytics(); err == nil {
			t.Fatal("Analytics: no error")
		}
		if _, err := r.Lookups(ctx, "outlets"); err == nil {
			t.Fatal("Lookups outlets: no error")
		}
		if _, err := r.MonitoringSummaryWithBus(ctx, false); err == nil {
			t.Fatal("MonitoringSummary: no error")
		}
		if _, err := r.ExportPage("outlets", "json"); err == nil {
			t.Fatal("ExportPage outlets: no error")
		}
		if _, err := r.GetOutlet("OUT-00001"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("GetOutlet: err = %v, want a read error, not not-found", err)
		}
	})

	t.Run("invoices", func(t *testing.T) {
		takeOffline(t, pool, "dms_invoices")
		if s, err := r.FinanceSummary(); err == nil {
			t.Fatalf("FinanceSummary: no error (%+v)", s)
		}
		if _, _, err := r.ListInvoices(ListOpts{}); err == nil {
			t.Fatal("ListInvoices: no error")
		}
	})

	t.Run("beats", func(t *testing.T) {
		takeOffline(t, pool, "dms_beats")
		if _, err := r.RoutesStats(); err == nil {
			t.Fatal("RoutesStats: no error")
		}
		if _, err := r.KPIBoard(); err == nil {
			t.Fatal("KPIBoard: no error")
		}
		// A failed beat check is an error, not "beat not found" (a 400).
		if _, err := pool.Exec(ctx, `INSERT INTO dms_distributors (id, name) VALUES ('D-READTEST', 'Read test') ON CONFLICT (id) DO NOTHING`); err != nil {
			t.Fatalf("seed distributor: %v", err)
		}
		_, err := r.CreateOutlet(models.OutletInput{Name: "x", DistributorID: "D-READTEST", BeatID: "B-1"})
		if err == nil || errors.Is(err, ErrInvalidInput) {
			t.Fatalf("CreateOutlet with beats unavailable: err = %v, want a read error, not invalid input", err)
		}
	})

	t.Run("beat outlets", func(t *testing.T) {
		// The secondary per-beat read fails the whole list, not just that beat.
		if _, err := pool.Exec(ctx, `INSERT INTO dms_beats (id, name) VALUES ('B-READTEST', 'Read test') ON CONFLICT (id) DO NOTHING`); err != nil {
			t.Fatalf("seed beat: %v", err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM dms_beats WHERE id = 'B-READTEST'`) })
		takeOffline(t, pool, "dms_beat_outlets")
		if _, _, err := r.ListBeats(ListOpts{}); err == nil {
			t.Fatal("ListBeats: no error")
		}
	})

	t.Run("secondary invoices", func(t *testing.T) {
		takeOffline(t, pool, "dms_secondary_invoices")
		if _, _, err := r.ListSecondaryInvoices(DocFilter{}); err == nil {
			t.Fatal("ListSecondaryInvoices: no error")
		}
		if _, err := r.OutletOutstanding("OUT-00001"); err == nil {
			t.Fatal("OutletOutstanding: no error")
		}
		if _, err := r.GetSecondaryInvoice("SINV-00001"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("GetSecondaryInvoice: err = %v, want a read error, not not-found", err)
		}
	})
}
