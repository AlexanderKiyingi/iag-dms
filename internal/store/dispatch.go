package store

import (
	"context"
	"strings"

	"github.com/iag/dms/backend/internal/models"
)

func (r *Repository) bg() context.Context { return context.Background() }

func (r *Repository) ListDistributors(opts ListOpts) ([]models.Distributor, int, error) {
	if r.pool != nil {
		return r.pgListDistributors(r.bg(), opts)
	}
	items, total := r.mem.listDistributors(opts)
	return items, total, nil
}

func (r *Repository) CreateDistributor(in models.DistributorInput) (models.Distributor, error) {
	if strings.TrimSpace(in.Name) == "" {
		return models.Distributor{}, invalid("a distributor needs a name")
	}
	if in.Tier <= 0 {
		in.Tier = 1
	}
	owner, err := salesOwner(in.SalesOwner)
	if err != nil {
		return models.Distributor{}, err
	}
	in.SalesOwner = owner
	in.Status = lower(in.Status)
	if in.Status == "" {
		in.Status = "active"
	}
	if r.pool != nil {
		return r.pgCreateDistributor(r.bg(), in)
	}
	return r.mem.createDistributor(in)
}

func (r *Repository) GetDistributor(id string) (models.Distributor, error) {
	if r.pool != nil {
		return r.pgGetDistributor(r.bg(), id)
	}
	return r.mem.getDistributor(id)
}

func (r *Repository) ListOutlets(opts ListOpts) ([]models.Outlet, int, error) {
	if r.pool != nil {
		return r.pgListOutlets(r.bg(), opts)
	}
	items, total := r.mem.listOutlets(opts)
	return items, total, nil
}

func (r *Repository) GetOutlet(id string) (models.Outlet, error) {
	if r.pool != nil {
		return r.pgGetOutlet(r.bg(), id)
	}
	return r.mem.getOutlet(id)
}

func (r *Repository) CreateOutlet(in models.OutletInput) (models.Outlet, error) {
	if r.pool != nil {
		return r.pgCreateOutlet(r.bg(), in)
	}
	return r.mem.createOutlet(in)
}

func (r *Repository) ListOrders(opts ListOpts) ([]models.Order, int, error) {
	if r.pool != nil {
		return r.pgListOrders(r.bg(), opts)
	}
	items, total := r.mem.listOrders(opts)
	return items, total, nil
}

func (r *Repository) GetOrder(id string) (models.Order, error) {
	if r.pool != nil {
		return r.pgGetOrder(r.bg(), id)
	}
	return r.mem.getOrder(id)
}

func (r *Repository) CreateOrder(in models.OrderInput) (models.Order, error) {
	if r.pool != nil {
		return r.pgCreateOrder(r.bg(), in)
	}
	return r.mem.createOrder(in), nil
}

func (r *Repository) UpdateOrderStatus(id, status string) (models.Order, error) {
	if r.pool != nil {
		return r.pgUpdateOrderStatus(r.bg(), id, status)
	}
	return r.mem.updateOrderStatus(id, status)
}

func (r *Repository) OrdersBoard() (map[string][]models.Order, error) {
	if r.pool != nil {
		return r.pgOrdersBoard(r.bg())
	}
	return r.mem.ordersBoard(), nil
}

func (r *Repository) ListBeats(opts ListOpts) ([]models.Beat, int, error) {
	if r.pool != nil {
		return r.pgListBeats(r.bg(), opts)
	}
	items, total := r.mem.listBeats(opts)
	return items, total, nil
}

func (r *Repository) GetBeat(id string) (models.Beat, error) {
	if r.pool != nil {
		return r.pgGetBeat(r.bg(), id)
	}
	return r.mem.getBeat(id)
}

func (r *Repository) ListReps(opts ListOpts) ([]models.FieldRep, int, error) {
	if r.pool != nil {
		return r.pgListReps(r.bg(), opts)
	}
	items, total := r.mem.listReps(opts)
	return items, total, nil
}

func (r *Repository) ListCheckIns(opts ListOpts) ([]models.CheckIn, int, error) {
	if r.pool != nil {
		return r.pgListCheckIns(r.bg(), opts)
	}
	items, total := r.mem.listCheckIns(opts)
	return items, total, nil
}

func (r *Repository) CreateCheckIn(in models.CheckInInput) (models.CheckIn, error) {
	if r.pool != nil {
		return r.pgCreateCheckIn(r.bg(), in)
	}
	return r.mem.createCheckIn(in), nil
}

func (r *Repository) CreateVisitReport(in models.VisitReportInput) (models.VisitReport, error) {
	if r.pool != nil {
		return r.pgCreateVisitReport(r.bg(), in)
	}
	return r.mem.createVisitReport(in), nil
}

func (r *Repository) Journey(repID string) (models.JourneyDay, error) {
	if r.pool != nil {
		return r.pgJourney(r.bg(), repID)
	}
	return r.mem.journey(repID), nil
}

func (r *Repository) ListPromotions(opts ListOpts) ([]models.Promotion, int, error) {
	if r.pool != nil {
		return r.pgListPromotions(r.bg(), opts)
	}
	items, total := r.mem.listPromotions(opts)
	return items, total, nil
}

func (r *Repository) ListClaims(opts ListOpts) ([]models.Claim, int, error) {
	if r.pool != nil {
		return r.pgListClaims(r.bg(), opts)
	}
	items, total := r.mem.listClaims(opts)
	return items, total, nil
}

func (r *Repository) ListDispatches(opts ListOpts) ([]models.Dispatch, int, error) {
	if r.pool != nil {
		return r.pgListDispatches(r.bg(), opts)
	}
	items, total := r.mem.listDispatches(opts)
	return items, total, nil
}

func (r *Repository) ListStock(opts ListOpts) ([]models.StockPosition, int, error) {
	if r.pool != nil {
		return r.pgListStock(r.bg(), opts)
	}
	items, total := r.mem.listStock(opts)
	return items, total, nil
}

func (r *Repository) ListSKUs(opts ListOpts) ([]models.SKU, int, error) {
	if r.pool != nil {
		return r.pgListSKUs(r.bg(), opts)
	}
	items, total := r.mem.listSKUs(opts)
	return items, total, nil
}

func (r *Repository) ListInvoices(opts ListOpts) ([]models.Invoice, int, error) {
	if r.pool != nil {
		return r.pgListInvoices(r.bg(), opts)
	}
	items, total := r.mem.listInvoices(opts)
	return items, total, nil
}

func (r *Repository) CreateInvoice(in models.InvoiceInput) (models.Invoice, error) {
	if r.pool != nil {
		return r.pgCreateInvoice(r.bg(), in)
	}
	return r.mem.createInvoice(in), nil
}

func (r *Repository) ListPricing() ([]models.PricingTemplate, error) {
	if r.pool != nil {
		return r.pgListPricing(r.bg())
	}
	return r.mem.listPricing(), nil
}

func (r *Repository) ListReports() ([]models.ReportTemplate, error) {
	if r.pool != nil {
		return r.pgListReports(r.bg())
	}
	return r.mem.listReports(), nil
}

func (r *Repository) ListExecution(opts ListOpts) ([]models.ExecutionTask, int, error) {
	if r.pool != nil {
		return r.pgListExecution(r.bg(), opts)
	}
	items, total := r.mem.listExecution(opts)
	return items, total, nil
}

func (r *Repository) FinanceSummary() (models.FinanceSummary, error) {
	if r.pool != nil {
		return r.pgFinanceSummary(r.bg())
	}
	return r.mem.financeSummary(), nil
}

func (r *Repository) PatchOutlet(id string, patch models.OutletPatch) (models.Outlet, error) {
	if r.pool != nil {
		return r.pgPatchOutlet(r.bg(), id, patch)
	}
	return r.mem.patchOutlet(id, patch)
}

func (r *Repository) GetInvoice(id string) (models.Invoice, error) {
	if r.pool != nil {
		return r.pgGetInvoice(r.bg(), id)
	}
	return r.mem.getInvoice(id)
}

func (r *Repository) ListVisitReports(opts ListOpts) ([]models.VisitReport, int, error) {
	if r.pool != nil {
		return r.pgListVisitReports(r.bg(), opts)
	}
	items, total := r.mem.listVisitReports(opts)
	return items, total, nil
}

func (r *Repository) CompleteCheckIn(id string) (models.CheckIn, error) {
	if r.pool != nil {
		return r.pgCompleteCheckIn(r.bg(), id)
	}
	return r.mem.completeCheckIn(id)
}

func (r *Repository) CreateClaim(in models.ClaimInput) (models.Claim, error) {
	if r.pool != nil {
		return r.pgCreateClaim(r.bg(), in)
	}
	return r.mem.createClaim(in), nil
}

func (r *Repository) CreatePromotion(in models.PromotionInput) (models.Promotion, error) {
	if r.pool != nil {
		return r.pgCreatePromotion(r.bg(), in)
	}
	return r.mem.createPromotion(in), nil
}

func (r *Repository) CreateDispatch(in models.DispatchInput) (models.Dispatch, error) {
	if r.pool != nil {
		return r.pgCreateDispatch(r.bg(), in)
	}
	return r.mem.createDispatch(in), nil
}

// ---- Deletes ---------------------------------------------------------------

func (r *Repository) DeleteOutlet(id string) error {
	if r.pool != nil {
		return r.pgDeleteOutlet(r.bg(), id)
	}
	return r.mem.deleteOutlet(id)
}

func (r *Repository) DeleteOrder(id string) error {
	if r.pool != nil {
		return r.pgDeleteOrder(r.bg(), id)
	}
	return r.mem.deleteOrder(id)
}

func (r *Repository) DeleteVisitReport(id string) error {
	if r.pool != nil {
		return r.pgDelete(r.bg(), "dms_visit_reports", id)
	}
	return r.mem.deleteVisitReport(id)
}

func (r *Repository) DeleteCheckIn(id string) error {
	if r.pool != nil {
		return r.pgDeleteCheckIn(r.bg(), id)
	}
	return r.mem.deleteCheckIn(id)
}

func (r *Repository) DeletePromotion(id string) error {
	if r.pool != nil {
		return r.pgDeletePromotion(r.bg(), id)
	}
	return r.mem.deletePromotion(id)
}

func (r *Repository) DeleteClaim(id string) error {
	if r.pool != nil {
		return r.pgDeleteClaim(r.bg(), id)
	}
	return r.mem.deleteClaim(id)
}

func (r *Repository) DeleteDispatch(id string) error {
	if r.pool != nil {
		return r.pgDeleteDispatch(r.bg(), id)
	}
	return r.mem.deleteDispatch(id)
}

func (r *Repository) DeleteInvoice(id string) error {
	if r.pool != nil {
		return r.pgDeleteInvoice(r.bg(), id)
	}
	return r.mem.deleteInvoice(id)
}

// ---- Patches ---------------------------------------------------------------

func (r *Repository) PatchPromotion(id string, patch models.PromotionPatch) (models.Promotion, error) {
	if r.pool != nil {
		return r.pgPatchPromotion(r.bg(), id, patch)
	}
	return r.mem.patchPromotion(id, patch)
}

func (r *Repository) PatchClaim(id string, patch models.ClaimPatch) (models.Claim, error) {
	if r.pool != nil {
		return r.pgPatchClaim(r.bg(), id, patch)
	}
	return r.mem.patchClaim(id, patch)
}

func (r *Repository) PatchDispatch(id string, patch models.DispatchPatch) (models.Dispatch, error) {
	if r.pool != nil {
		return r.pgPatchDispatch(r.bg(), id, patch)
	}
	return r.mem.patchDispatch(id, patch)
}

func (r *Repository) PatchInvoice(id string, patch models.InvoicePatch) (models.Invoice, error) {
	if r.pool != nil {
		return r.pgPatchInvoice(r.bg(), id, patch)
	}
	return r.mem.patchInvoice(id, patch)
}

func (r *Repository) RunReport(in models.ReportRunInput) (models.ReportRun, error) {
	if r.pool != nil {
		return r.pgRunReport(r.bg(), in)
	}
	return r.mem.runReport(in), nil
}

func (r *Repository) ExportPage(page, format string) (models.ExportPayload, error) {
	if r.pool != nil {
		return r.pgExportPage(r.bg(), page, format)
	}
	return r.mem.exportPage(page, format), nil
}

func (r *Repository) KPIBoard() (models.KPIBoard, error) {
	if r.pool != nil {
		return r.pgKPIBoard(r.bg())
	}
	return r.mem.kpiBoard(), nil
}

func (r *Repository) Analytics() (models.AnalyticsSummary, error) {
	if r.pool != nil {
		return r.pgAnalytics(r.bg())
	}
	return r.mem.analytics(), nil
}

func (r *Repository) Forecast(sku string) (models.Forecast, error) {
	if r.pool != nil {
		return r.pgForecast(r.bg(), sku)
	}
	return r.mem.forecast(sku), nil
}

func (r *Repository) Search(q string, limit int) ([]models.SearchResult, error) {
	if r.pool != nil {
		return r.pgSearch(r.bg(), q, limit)
	}
	return r.mem.search(q, limit), nil
}

func (r *Repository) OutletStats() (map[string]any, error) {
	if r.pool != nil {
		return r.pgOutletStats(r.bg())
	}
	return r.mem.outletStats(), nil
}

func (r *Repository) RoutesStats() (map[string]any, error) {
	if r.pool != nil {
		return r.pgRoutesStats(r.bg())
	}
	return r.mem.routesStats(), nil
}

func (r *Repository) CheckInStats() (map[string]any, error) {
	if r.pool != nil {
		return r.pgCheckInStats(r.bg())
	}
	return r.mem.checkInStats(), nil
}

func (r *Repository) OrdersStats() (map[string]any, error) {
	if r.pool != nil {
		return r.pgOrdersStats(r.bg())
	}
	return r.mem.ordersStats(), nil
}
