package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/iag/dms/backend/internal/models"
)

// The dashboard reads below return their errors. They used to drop them, so a
// database outage or a table behind on migrations showed as zero counts and
// empty panels — indistinguishable from a quiet day.

func (r *Repository) pgOverview(ctx context.Context) (models.Overview, error) {
	// Real data only — no seeded demo fallback. An empty DB yields empty
	// sections and the frontend renders honest empty states.
	var o models.Overview

	var outletCount, activeOutlets int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::int, COUNT(*) FILTER (WHERE status = 'active')::int FROM dms_outlets`).Scan(&outletCount, &activeOutlets); err != nil {
		return o, fmt.Errorf("overview outlets: %w", err)
	}

	var orderSum float64
	var orderCount int
	if err := r.pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount_ugx),0), COUNT(*)::int FROM dms_orders WHERE status NOT IN ('delivered','cancelled')`).Scan(&orderSum, &orderCount); err != nil {
		return o, fmt.Errorf("overview orders: %w", err)
	}

	if outletCount > 0 {
		prodPct := int(math.Round(float64(activeOutlets) / float64(outletCount) * 100))
		o.KPIs = []models.KPI{
			{Key: "sell_out", Label: "Sell-Out (Wk)", Value: fmtMillionsUGX(orderSum), Unit: "M UGX", Trend: "▲ from live orders", Sub: fmt.Sprintf("%d open orders", orderCount)},
			{Key: "outlets", Label: "Active Outlets", Value: fmt.Sprintf("%d", activeOutlets), Unit: fmt.Sprintf("/%d", outletCount), Trend: fmt.Sprintf("▲ %d%% active", prodPct)},
		}
	}

	regions, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.RegionPin, error) {
		var rp models.RegionPin
		err := row.Scan(&rp.Name, &rp.RevenueUGX, &rp.Distributors)
		return rp, err
	}, `
		SELECT region, COALESCE(SUM(revenue_ugx),0)::float8, COUNT(*)::int
		FROM dms_distributors GROUP BY region ORDER BY SUM(revenue_ugx) DESC LIMIT 8`)
	if err != nil {
		return o, fmt.Errorf("overview regions: %w", err)
	}
	if len(regions) > 0 {
		o.Regions = regions
	}

	mix, err := r.pgChannelMix(ctx)
	if err != nil {
		return o, fmt.Errorf("overview channel mix: %w", err)
	}
	if len(mix) > 0 {
		o.ChannelMix = mix
	}

	top, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.DistributorSummary, error) {
		var id, name, mgr, status string
		var rev float64
		err := row.Scan(&id, &name, &mgr, &rev, &status)
		return models.DistributorSummary{ID: id, Name: name, Rep: mgr, Value: fmtMillionsUGX(rev), Status: status}, err
	}, `
		SELECT id, name, manager, revenue_ugx, status FROM dms_distributors
		ORDER BY revenue_ugx DESC LIMIT 5`)
	if err != nil {
		return o, fmt.Errorf("overview top distributors: %w", err)
	}
	if len(top) > 0 {
		o.TopDistributors = top
	}

	risks, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.StockRisk, error) {
		var sr models.StockRisk
		err := row.Scan(&sr.SKU, &sr.DistributorID, &sr.CoverDays)
		return sr, err
	}, `
		SELECT sku, distributor_id, cover_days FROM dms_stock_positions
		WHERE cover_days < 4 ORDER BY cover_days ASC LIMIT 6`)
	if err != nil {
		return o, fmt.Errorf("overview stock risks: %w", err)
	}
	if len(risks) > 0 {
		o.StockRisks = risks
	}

	alerts, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.Alert, error) {
		var a models.Alert
		err := row.Scan(&a.ID, &a.Kind, &a.Title, &a.Detail)
		return a, err
	}, `SELECT id, kind, title, detail FROM dms_alerts ORDER BY title LIMIT 20`)
	if err != nil {
		return o, fmt.Errorf("overview alerts: %w", err)
	}
	if len(alerts) > 0 {
		o.Alerts = alerts
	}
	return o, nil
}

// pgChannelMix is outlets and quarter-to-date value per channel, with each
// channel's share of the total.
func (r *Repository) pgChannelMix(ctx context.Context) ([]models.ChannelMix, error) {
	mix, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.ChannelMix, error) {
		var m models.ChannelMix
		err := row.Scan(&m.Code, &m.Outlets, &m.ValueUGX)
		m.Name = m.Code
		return m, err
	}, `
		SELECT channel, COUNT(*)::int, COALESCE(SUM(qtd_value_ugx),0)::float8
		FROM dms_outlets GROUP BY channel ORDER BY SUM(qtd_value_ugx) DESC`)
	if err != nil {
		return nil, err
	}
	var total float64
	for _, m := range mix {
		total += m.ValueUGX
	}
	for i := range mix {
		if total > 0 {
			mix[i].MixShare = math.Round(mix[i].ValueUGX / total * 100)
		}
	}
	return mix, nil
}

func fmtMillionsUGX(v float64) string {
	if v >= 1_000_000 {
		return fmt.Sprintf("%.0f", v/1_000_000)
	}
	return fmt.Sprintf("%.0f", v/1000)
}

func (r *Repository) pgJourney(ctx context.Context, repID string) (models.JourneyDay, error) {
	day := models.JourneyDay{Date: time.Now().Format("2006-01-02"), RepID: repID}
	// An unknown rep has no beat: that is a genuine empty journey, not an error.
	var beatID string
	if err := r.pool.QueryRow(ctx, `SELECT beat_id FROM dms_field_reps WHERE id = $1`, repID).Scan(&beatID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return day, fmt.Errorf("journey rep %s: %w", repID, err)
	}

	stops, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.JourneyStop, error) {
		var stop models.JourneyStop
		err := row.Scan(&stop.Seq, &stop.OutletID, &stop.Outlet, &stop.BeatID)
		stop.Planned = fmt.Sprintf("%02d:%02d", 8+stop.Seq/2, (stop.Seq*10)%60)
		stop.Status = "planned"
		return stop, err
	}, `
		SELECT bo.seq, o.id, o.name, o.beat_id
		FROM dms_beat_outlets bo
		JOIN dms_outlets o ON o.id = bo.outlet_id
		JOIN dms_beats b ON b.id = bo.beat_id
		WHERE ($1 = '' OR b.rep_id = $1) AND ($2 = '' OR b.id = $2)
		ORDER BY bo.seq ASC LIMIT 12`, repID, beatID)
	if err != nil {
		return day, fmt.Errorf("journey stops: %w", err)
	}
	if len(stops) == 0 {
		return day, nil
	}
	if err := r.applyJourneyCheckInStatus(ctx, repID, stops); err != nil {
		return day, err
	}
	day.Stops = stops
	return day, nil
}

func (r *Repository) applyJourneyCheckInStatus(ctx context.Context, repID string, stops []models.JourneyStop) error {
	type checkIn struct{ outletID, status string }
	rows, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (checkIn, error) {
		var c checkIn
		err := row.Scan(&c.outletID, &c.status)
		return c, err
	}, `
		SELECT outlet_id, status FROM dms_check_ins
		WHERE rep_id = $1 AND arrived_at >= CURRENT_DATE
		ORDER BY arrived_at DESC
	`, repID)
	if err != nil {
		return fmt.Errorf("journey check-ins: %w", err)
	}
	completed := map[string]bool{}
	active := ""
	for _, c := range rows {
		if c.status == "completed" {
			completed[c.outletID] = true
		} else if active == "" {
			active = c.outletID
		}
	}
	for i := range stops {
		switch {
		case completed[stops[i].OutletID]:
			stops[i].Status = "completed"
		case stops[i].OutletID == active:
			stops[i].Status = "active"
		default:
			stops[i].Status = "planned"
		}
	}
	return nil
}

func (r *Repository) pgKPIBoard(ctx context.Context) (models.KPIBoard, error) {
	period := time.Now().Format("Jan 2006")
	type repVisits struct {
		id, name string
		visits   int
	}
	rows, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (repVisits, error) {
		var v repVisits
		err := row.Scan(&v.id, &v.name, &v.visits)
		return v, err
	}, `
		SELECT r.id, r.name, COUNT(c.id)::int
		FROM dms_field_reps r
		LEFT JOIN dms_check_ins c ON c.rep_id = r.id AND c.status = 'completed'
		GROUP BY r.id, r.name ORDER BY COUNT(c.id) DESC LIMIT 5`)
	if err != nil {
		return models.KPIBoard{}, fmt.Errorf("kpi leaderboard: %w", err)
	}
	var board []models.RepScore
	for i, v := range rows {
		board = append(board, models.RepScore{
			RepID: v.id, RepName: v.name, Points: float64(70 + v.visits*3), Rank: i + 1,
		})
	}
	stats, err := r.pgRoutesStats(ctx)
	if err != nil {
		return models.KPIBoard{}, err
	}
	checkIns, err := r.pgCheckInStats(ctx)
	if err != nil {
		return models.KPIBoard{}, err
	}
	strike, _ := stats["strikeRatePct"].(float64)
	journey, _ := stats["journeyCompletionPct"].(float64)
	callRate, _ := checkIns["callRate"].(float64)
	targets := []models.KPITarget{
		{Key: "strike_rate", Label: "Strike rate", Actual: strike, Target: 70, Unit: "%"},
		{Key: "journey_completion", Label: "Journey completion", Actual: journey, Target: 85, Unit: "%"},
		{Key: "call_rate", Label: "Call rate", Actual: callRate, Target: 8, Unit: "visits/rep"},
	}
	return models.KPIBoard{Period: period, Leaderboard: board, Targets: targets}, nil
}

func (r *Repository) pgAnalytics(ctx context.Context) (models.AnalyticsSummary, error) {
	cohorts, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.CohortRow, error) {
		var c models.CohortRow
		err := row.Scan(&c.Label, &c.Outlets, &c.Revenue)
		return c, err
	}, `
		SELECT channel, COUNT(*)::int, COALESCE(SUM(qtd_value_ugx),0)::float8
		FROM dms_outlets GROUP BY channel ORDER BY SUM(qtd_value_ugx) DESC`)
	if err != nil {
		return models.AnalyticsSummary{}, fmt.Errorf("analytics cohorts: %w", err)
	}

	var visited, ordered, invoiced int
	if err := r.pool.QueryRow(ctx, `
		SELECT (SELECT COUNT(*)::int FROM dms_outlets),
		       (SELECT COUNT(DISTINCT outlet_id)::int FROM dms_orders),
		       (SELECT COUNT(DISTINCT distributor_id)::int FROM dms_invoices)`).Scan(&visited, &ordered, &invoiced); err != nil {
		return models.AnalyticsSummary{}, fmt.Errorf("analytics funnel: %w", err)
	}

	funnel := []models.FunnelStep{
		{Stage: "Visited", Count: visited, Rate: 100},
	}
	if visited > 0 {
		funnel = append(funnel,
			models.FunnelStep{Stage: "Ordered", Count: ordered, Rate: math.Round(float64(ordered) / float64(visited) * 100)},
			models.FunnelStep{Stage: "Invoiced", Count: invoiced, Rate: math.Round(float64(invoiced) / float64(visited) * 100)},
		)
	}
	if len(cohorts) == 0 {
		return models.AnalyticsSummary{Funnel: funnel}, nil
	}
	return models.AnalyticsSummary{Cohorts: cohorts, Funnel: funnel}, nil
}

func (r *Repository) pgForecast(ctx context.Context, sku string) (models.Forecast, error) {
	if sku == "" {
		sku = "BG-AA-250"
	}
	points, err := queryAll(ctx, r.pool, func(row pgx.CollectableRow) (models.ForecastPoint, error) {
		var p models.ForecastPoint
		var actual, lower, upper *float64
		err := row.Scan(&p.Date, &p.Forecast, &actual, &lower, &upper)
		if actual != nil {
			p.Actual = *actual
		}
		if lower != nil {
			p.LowerBound = *lower
		}
		if upper != nil {
			p.UpperBound = *upper
		}
		return p, err
	}, `
		SELECT point_date::text, forecast, actual, lower_bound, upper_bound
		FROM dms_forecast_points WHERE sku = $1 ORDER BY point_date ASC`, sku)
	if err != nil {
		return models.Forecast{}, fmt.Errorf("forecast %s: %w", sku, err)
	}
	if len(points) == 0 {
		return models.Forecast{SKU: sku, HorizonDays: 28}, nil
	}
	return models.Forecast{SKU: sku, HorizonDays: 28, Points: points}, nil
}

func (r *Repository) pgRoutesStats(ctx context.Context) (map[string]any, error) {
	var beats, stops int
	var dist float64
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::int, COALESCE(SUM(stop_count),0)::int, COALESCE(AVG(distance_km),0)::float8 FROM dms_beats`).Scan(&beats, &stops, &dist); err != nil {
		return nil, fmt.Errorf("routes stats beats: %w", err)
	}
	if beats == 0 {
		return map[string]any{
			"activeBeats": 0, "avgStops": 0, "avgDistanceKm": 0,
			"strikeRatePct": 0.0, "journeyCompletionPct": 0.0, "onTimePct": 0.0,
		}, nil
	}
	avgStops := float64(stops) / float64(beats)

	var planned, completed int
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*)::int,
		       COUNT(*) FILTER (WHERE lower(status) IN ('completed','done','visited'))::int
		FROM dms_journey_assignments`).Scan(&planned, &completed); err != nil {
		return nil, fmt.Errorf("routes stats journeys: %w", err)
	}
	journeyPct := 0.0
	if planned > 0 {
		journeyPct = math.Round(float64(completed)/float64(planned)*1000) / 10
	}

	var visits, orderedOutlets int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM dms_check_ins WHERE status = 'completed'`).Scan(&visits); err != nil {
		return nil, fmt.Errorf("routes stats visits: %w", err)
	}
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT outlet_id)::int FROM dms_secondary_invoices
		WHERE lower(status) IN ('invoiced','paid','confirmed')`).Scan(&orderedOutlets); err != nil {
		return nil, fmt.Errorf("routes stats ordered outlets: %w", err)
	}
	strike := 0.0
	if visits > 0 {
		strike = math.Round(float64(orderedOutlets)/float64(visits)*1000) / 10
		if strike > 100 {
			strike = 100
		}
	}

	return map[string]any{
		"activeBeats": beats, "avgStops": math.Round(avgStops*10) / 10,
		"avgDistanceKm": math.Round(dist*10) / 10,
		"strikeRatePct": strike, "journeyCompletionPct": journeyPct,
		"onTimePct": journeyPct,
	}, nil
}

func (r *Repository) pgOrdersStats(ctx context.Context) (map[string]any, error) {
	var open, picking, delivery, delivered int
	var val float64
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE status = 'draft')::int,
		       COUNT(*) FILTER (WHERE status = 'picking')::int,
		       COUNT(*) FILTER (WHERE status = 'delivery')::int,
		       COUNT(*) FILTER (WHERE status = 'delivered')::int,
		       COALESCE(SUM(amount_ugx) FILTER (WHERE status IN ('draft','submitted','picking','delivery')), 0)
		FROM dms_orders`).Scan(&open, &picking, &delivery, &delivered, &val); err != nil {
		return nil, fmt.Errorf("orders stats: %w", err)
	}
	return map[string]any{
		"open": open, "picking": picking, "outForDelivery": delivery, "deliveredToday": delivered,
		"openValueUgx": val,
	}, nil
}

func (r *Repository) pgCheckInStats(ctx context.Context) (map[string]any, error) {
	var total, clocked, visits int
	if err := r.pool.QueryRow(ctx, `
		SELECT (SELECT COUNT(*)::int FROM dms_field_reps),
		       (SELECT COUNT(*)::int FROM dms_field_reps WHERE status = 'clocked_in'),
		       (SELECT COUNT(*)::int FROM dms_check_ins WHERE arrived_at >= CURRENT_DATE)`).Scan(&total, &clocked, &visits); err != nil {
		return nil, fmt.Errorf("check-in stats: %w", err)
	}
	if total == 0 {
		return map[string]any{"clockedIn": 0, "totalReps": 0, "visitsToday": 0, "callRate": 0.0}, nil
	}
	callRate := math.Round(float64(visits)/float64(total)*10) / 10
	return map[string]any{
		"clockedIn": clocked, "totalReps": total, "visitsToday": visits, "callRate": callRate,
	}, nil
}

func (r *Repository) pgOutletStats(ctx context.Context) (map[string]any, error) {
	var total, active int
	var sumQtd float64
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*)::int,
		       COUNT(*) FILTER (WHERE status = 'active')::int,
		       COALESCE(SUM(qtd_value_ugx),0)::float8
		FROM dms_outlets`).Scan(&total, &active, &sumQtd); err != nil {
		return nil, fmt.Errorf("outlet stats: %w", err)
	}
	if total == 0 {
		return map[string]any{"universe": 0, "productivePct": 0, "avgDropUgx": 0}, nil
	}
	prodPct := int(math.Round(float64(active) / float64(total) * 100))
	avgDrop := int(sumQtd / float64(total))
	return map[string]any{
		"universe": total, "productivePct": prodPct,
		"avgDropUgx": avgDrop,
	}, nil
}
