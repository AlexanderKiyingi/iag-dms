package models

import (
	"strings"
	"time"
)

// Page domains mirror the DMS frontend (dmsiag) sidebar sections.

type Overview struct {
	KPIs            []KPI                `json:"kpis"`
	Regions         []RegionPin          `json:"regions"`
	ChannelMix      []ChannelMix         `json:"channelMix"`
	Alerts          []Alert              `json:"alerts"`
	TopDistributors []DistributorSummary `json:"topDistributors"`
	StockRisks      []StockRisk          `json:"stockRisks"`
}

type KPI struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
	Trend string `json:"trend,omitempty"`
	Sub   string `json:"sub,omitempty"`
}

type RegionPin struct {
	Name         string  `json:"name"`
	RevenueUGX   float64 `json:"revenueUgx"`
	Distributors int     `json:"distributors"`
}

type ChannelMix struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Outlets  int     `json:"outlets"`
	ValueUGX float64 `json:"valueUgx"`
	MixShare float64 `json:"mixSharePct"`
}

type Alert struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Age    string `json:"age,omitempty"`
}

type DistributorSummary struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Rep    string `json:"rep,omitempty"`
	Value  string `json:"value,omitempty"`
	Status string `json:"status,omitempty"`
}

type StockRisk struct {
	SKU           string  `json:"sku"`
	DistributorID string  `json:"distributorId"`
	CoverDays     float64 `json:"coverDays"`
}

type Distributor struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Tier        int       `json:"tier"`
	Region      string    `json:"region"`
	Manager     string    `json:"manager,omitempty"`
	Outlets     int       `json:"outlets"`
	SellInRate  float64   `json:"sellInRatePct"`
	RevenueUGX  float64   `json:"revenueUgx"`
	Status      string    `json:"status"`
	OnboardedAt time.Time `json:"onboardedAt,omitempty"`
	// FinanceCustomerCode is the Finance customer this distributor is invoiced
	// as (decision C1: Finance owns IAG's customers). '' = not linked yet.
	FinanceCustomerCode string `json:"financeCustomerCode"`
	// SalesOwner: "own", "independent", or "" to follow the default setting.
	SalesOwner string `json:"salesOwner"`
}

// DistributorInput creates a distributor — the root every outlet is filed
// under. The demo seed that used to provide one was purged (migration 0008),
// so without this a fresh DMS can never accept its first retailer.
type DistributorInput struct {
	Name    string `json:"name"`
	Tier    int    `json:"tier"`
	Region  string `json:"region"`
	Manager string `json:"manager"`
	Status  string `json:"status"`
	// FinanceCustomerCode links the distributor to its Finance customer.
	FinanceCustomerCode string `json:"financeCustomerCode"`
	SalesOwner          string `json:"salesOwner"`
}

// DistributorPatch edits a distributor; nil leaves a field as it is.
type DistributorPatch struct {
	Name                *string `json:"name,omitempty"`
	Tier                *int    `json:"tier,omitempty"`
	Region              *string `json:"region,omitempty"`
	Manager             *string `json:"manager,omitempty"`
	Status              *string `json:"status,omitempty"`
	FinanceCustomerCode *string `json:"financeCustomerCode,omitempty"`
	SalesOwner          *string `json:"salesOwner,omitempty"`
}

// IsEmpty reports whether the patch carries nothing to apply.
func (p DistributorPatch) IsEmpty() bool {
	return p.Name == nil && p.Tier == nil && p.Region == nil && p.Manager == nil &&
		p.Status == nil && p.FinanceCustomerCode == nil && p.SalesOwner == nil
}

// Apply folds the patch into a distributor.
func (p DistributorPatch) Apply(d *Distributor) {
	if p.SalesOwner != nil {
		d.SalesOwner = *p.SalesOwner
	}
	if p.Name != nil {
		d.Name = *p.Name
	}
	if p.Tier != nil {
		d.Tier = *p.Tier
	}
	if p.Region != nil {
		d.Region = *p.Region
	}
	if p.Manager != nil {
		d.Manager = *p.Manager
	}
	if p.Status != nil {
		d.Status = *p.Status
	}
	if p.FinanceCustomerCode != nil {
		d.FinanceCustomerCode = *p.FinanceCustomerCode
	}
}

type Outlet struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Address       string  `json:"address"`
	Channel       string  `json:"channel"`
	DistributorID string  `json:"distributorId"`
	BeatID        string  `json:"beatId"`
	QTDValueUGX   float64 `json:"qtdValueUgx"`
	Frequency     string  `json:"frequency"`
	Score         string  `json:"score"`
	Status        string  `json:"status"`
	Lat           float64 `json:"lat,omitempty"`
	Lng           float64 `json:"lng,omitempty"`
	// Commercial profile (migration 0010): what a retailer-facing desk keeps
	// about an outlet beyond where it is and which beat visits it.
	Contact        string  `json:"contact"`
	Phone          string  `json:"phone"`
	RadiusM        float64 `json:"radiusM"`
	CreditLimitUGX float64 `json:"creditLimitUgx"`
	PaymentTerms   string  `json:"paymentTerms"`
	PriceList      string  `json:"priceList"`
	Segment        string  `json:"segment"`
	VolumeTier     string  `json:"volumeTier"`
	KYCStatus      string  `json:"kycStatus"`
	LicenseExpiry  string  `json:"licenseExpiry,omitempty"`
	Notes          string  `json:"notes"`
	// Live receivable for this outlet — maintained by secondary invoices,
	// collections and outlet returns (migration 0011); never set directly.
	OutstandingUGX float64        `json:"outstandingUgx"`
	Attrs          map[string]any `json:"attrs"`
	// FinanceCustomerCode: set only for an outlet IAG invoices directly; the
	// Finance customer it is billed as. Outlets are otherwise the
	// distributor's customers and have none (decision C1).
	FinanceCustomerCode string `json:"financeCustomerCode"`
}

// Known price-list / volume-tier labels the distribution desk offers. Stored
// lowercase; unknown values pass through so legacy free-text rows stay valid.
var PriceLists = []string{"wholesale", "retail", "other"}
var VolumeTiers = []string{"bronze", "silver", "gold", "platinum", "other"}

func NormalizePriceList(raw string) string {
	return normalizeDeskLabel(raw, PriceLists)
}

func NormalizeVolumeTier(raw string) string {
	return normalizeDeskLabel(raw, VolumeTiers)
}

func normalizeDeskLabel(raw string, allowed []string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" {
		return ""
	}
	for _, a := range allowed {
		if key == a {
			return a
		}
	}
	// Accept "Whole sale" / "Volume Gold" style labels from older forms.
	compact := strings.ReplaceAll(key, " ", "")
	for _, a := range allowed {
		if compact == a {
			return a
		}
	}
	return key
}

type OutletInput struct {
	Name          string  `json:"name"`
	Address       string  `json:"address"`
	Channel       string  `json:"channel"`
	DistributorID string  `json:"distributorId"`
	BeatID        string  `json:"beatId,omitempty"`
	Lat           float64 `json:"lat,omitempty"`
	Lng           float64 `json:"lng,omitempty"`

	Contact        string         `json:"contact"`
	Phone          string         `json:"phone"`
	RadiusM        float64        `json:"radiusM"`
	CreditLimitUGX float64        `json:"creditLimitUgx"`
	PaymentTerms   string         `json:"paymentTerms"`
	PriceList      string         `json:"priceList"`
	Segment        string         `json:"segment"`
	VolumeTier     string         `json:"volumeTier"`
	KYCStatus      string         `json:"kycStatus"`
	LicenseExpiry  string         `json:"licenseExpiry"`
	Notes          string         `json:"notes"`
	Attrs          map[string]any `json:"attrs"`

	FinanceCustomerCode string `json:"financeCustomerCode"`
}

// OutletPatch uses pointers for the numeric and clearable fields so a caller
// can deliberately send 0 / "" — a plain zero value would be indistinguishable
// from "not sent" and the field could never be cleared.
type OutletPatch struct {
	Name      string   `json:"name,omitempty"`
	Address   string   `json:"address,omitempty"`
	Channel   string   `json:"channel,omitempty"`
	BeatID    *string  `json:"beatId,omitempty"`
	Status    string   `json:"status,omitempty"`
	Score     string   `json:"score,omitempty"`
	Frequency string   `json:"frequency,omitempty"`
	Lat       *float64 `json:"lat,omitempty"`
	Lng       *float64 `json:"lng,omitempty"`

	Contact        *string        `json:"contact,omitempty"`
	Phone          *string        `json:"phone,omitempty"`
	RadiusM        *float64       `json:"radiusM,omitempty"`
	CreditLimitUGX *float64       `json:"creditLimitUgx,omitempty"`
	PaymentTerms   *string        `json:"paymentTerms,omitempty"`
	PriceList      *string        `json:"priceList,omitempty"`
	Segment        *string        `json:"segment,omitempty"`
	VolumeTier     *string        `json:"volumeTier,omitempty"`
	KYCStatus      *string        `json:"kycStatus,omitempty"`
	LicenseExpiry  *string        `json:"licenseExpiry,omitempty"`
	Notes          *string        `json:"notes,omitempty"`
	Attrs          map[string]any `json:"attrs,omitempty"`

	FinanceCustomerCode *string `json:"financeCustomerCode,omitempty"`
}

// IsEmpty reports whether the patch carries nothing to apply.
func (p OutletPatch) IsEmpty() bool {
	return p.Name == "" && p.Address == "" && p.Channel == "" && p.BeatID == nil &&
		p.Status == "" && p.Score == "" && p.Frequency == "" && p.Lat == nil && p.Lng == nil &&
		p.Contact == nil && p.Phone == nil && p.RadiusM == nil && p.CreditLimitUGX == nil &&
		p.PaymentTerms == nil && p.PriceList == nil && p.Segment == nil && p.VolumeTier == nil &&
		p.KYCStatus == nil && p.LicenseExpiry == nil && p.Notes == nil && p.Attrs == nil &&
		p.FinanceCustomerCode == nil
}

// Apply folds the patch into an outlet. Shared by the memory and Postgres
// stores so the two cannot drift on which fields a PATCH honours.
func (p OutletPatch) Apply(o *Outlet) {
	if p.Name != "" {
		o.Name = p.Name
	}
	if p.Address != "" {
		o.Address = p.Address
	}
	if p.Channel != "" {
		o.Channel = p.Channel
	}
	if p.BeatID != nil {
		o.BeatID = *p.BeatID
	}
	if p.Status != "" {
		o.Status = p.Status
	}
	if p.Score != "" {
		o.Score = p.Score
	}
	if p.Frequency != "" {
		o.Frequency = p.Frequency
	}
	if p.Lat != nil {
		o.Lat = *p.Lat
	}
	if p.Lng != nil {
		o.Lng = *p.Lng
	}
	if p.Contact != nil {
		o.Contact = *p.Contact
	}
	if p.Phone != nil {
		o.Phone = *p.Phone
	}
	if p.RadiusM != nil {
		o.RadiusM = *p.RadiusM
	}
	if p.CreditLimitUGX != nil {
		o.CreditLimitUGX = *p.CreditLimitUGX
	}
	if p.PaymentTerms != nil {
		o.PaymentTerms = *p.PaymentTerms
	}
	if p.PriceList != nil {
		o.PriceList = NormalizePriceList(*p.PriceList)
	}
	if p.Segment != nil {
		o.Segment = *p.Segment
	}
	if p.VolumeTier != nil {
		o.VolumeTier = NormalizeVolumeTier(*p.VolumeTier)
	}
	if p.KYCStatus != nil {
		o.KYCStatus = *p.KYCStatus
	}
	if p.LicenseExpiry != nil {
		o.LicenseExpiry = *p.LicenseExpiry
	}
	if p.Notes != nil {
		o.Notes = *p.Notes
	}
	if p.Attrs != nil {
		o.Attrs = p.Attrs
	}
	if p.FinanceCustomerCode != nil {
		o.FinanceCustomerCode = *p.FinanceCustomerCode
	}
}

type Order struct {
	ID            string    `json:"id"`
	OutletID      string    `json:"outletId"`
	OutletName    string    `json:"outletName,omitempty"`
	DistributorID string    `json:"distributorId"`
	RepID         string    `json:"repId,omitempty"`
	Status        string    `json:"status"`
	AmountUGX     float64   `json:"amountUgx"`
	Currency      string    `json:"currency"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type OrderInput struct {
	OutletID      string  `json:"outletId"`
	DistributorID string  `json:"distributorId"`
	RepID         string  `json:"repId,omitempty"`
	AmountUGX     float64 `json:"amountUgx"`
}

type Beat struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	RepID      string   `json:"repId"`
	RepName    string   `json:"repName,omitempty"`
	StopCount  int      `json:"stopCount"`
	DistanceKm float64  `json:"distanceKm"`
	Status     string   `json:"status"`
	Progress   string   `json:"progress,omitempty"`
	OutletIDs  []string `json:"outletIds,omitempty"`
}

type FieldRep struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	BeatID string `json:"beatId"`
	Region string `json:"region"`
	Level  string `json:"level"`
	Status string `json:"status"`
}

type CheckIn struct {
	ID        string    `json:"id"`
	RepID     string    `json:"repId"`
	OutletID  string    `json:"outletId"`
	Lat       float64   `json:"lat"`
	Lng       float64   `json:"lng"`
	ArrivedAt time.Time `json:"arrivedAt"`
	Status    string    `json:"status"`
}

type CheckInInput struct {
	RepID    string  `json:"repId"`
	OutletID string  `json:"outletId"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
}

type VisitReport struct {
	ID        string    `json:"id"`
	RepID     string    `json:"repId"`
	OutletID  string    `json:"outletId"`
	Outcome   string    `json:"outcome"`
	Notes     string    `json:"notes"`
	Lat       float64   `json:"lat"`
	Lng       float64   `json:"lng"`
	CreatedAt time.Time `json:"createdAt"`
}

type VisitReportInput struct {
	RepID    string  `json:"repId"`
	OutletID string  `json:"outletId"`
	Outcome  string  `json:"outcome"`
	Notes    string  `json:"notes"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
}

type JourneyDay struct {
	Date  string        `json:"date"`
	RepID string        `json:"repId"`
	Stops []JourneyStop `json:"stops"`
}

type JourneyStop struct {
	Seq      int    `json:"seq"`
	OutletID string `json:"outletId"`
	Outlet   string `json:"outletName"`
	BeatID   string `json:"beatId"`
	Planned  string `json:"plannedTime"`
	Status   string `json:"status"`
}

type Promotion struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	SKU     string  `json:"sku"`
	ROI     float64 `json:"roi"`
	Status  string  `json:"status"`
	Outlets int     `json:"outlets,omitempty"`
}

type PromotionInput struct {
	Name    string  `json:"name"`
	SKU     string  `json:"sku"`
	Outlets int     `json:"outlets,omitempty"`
	ROI     float64 `json:"roi,omitempty"`
}

// PromotionPatch carries partial updates; nil pointers / empty strings are left
// unchanged so callers can PATCH a single field.
type PromotionPatch struct {
	Name    string   `json:"name,omitempty"`
	SKU     string   `json:"sku,omitempty"`
	Status  string   `json:"status,omitempty"`
	ROI     *float64 `json:"roi,omitempty"`
	Outlets *int     `json:"outlets,omitempty"`
}

type Claim struct {
	ID        string    `json:"id"`
	OutletID  string    `json:"outletId"`
	Type      string    `json:"type"`
	Status    string    `json:"status"`
	AmountUGX float64   `json:"amountUgx"`
	CreatedAt time.Time `json:"createdAt"`
}

type ClaimInput struct {
	OutletID  string  `json:"outletId"`
	Type      string  `json:"type"`
	AmountUGX float64 `json:"amountUgx"`
}

type ClaimPatch struct {
	Type      string   `json:"type,omitempty"`
	Status    string   `json:"status,omitempty"`
	AmountUGX *float64 `json:"amountUgx,omitempty"`
}

type Dispatch struct {
	ID        string    `json:"id"`
	TruckID   string    `json:"truckId"`
	Driver    string    `json:"driver,omitempty"`
	OrderIDs  []string  `json:"orderIds"`
	Status    string    `json:"status"`
	ETA       string    `json:"eta,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type DispatchInput struct {
	TruckID  string   `json:"truckId"`
	Driver   string   `json:"driver,omitempty"`
	OrderIDs []string `json:"orderIds"`
	ETA      string   `json:"eta,omitempty"`
}

type DispatchPatch struct {
	TruckID string `json:"truckId,omitempty"`
	Driver  string `json:"driver,omitempty"`
	Status  string `json:"status,omitempty"`
	ETA     string `json:"eta,omitempty"`
}

type SKU struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	CoverDays float64 `json:"coverDays,omitempty"`
	QtyOnHand int     `json:"qtyOnHand,omitempty"`
	Warehouse string  `json:"warehouse,omitempty"`
	SCAScore  float64 `json:"scaScore,omitempty"`
}

type StockPosition struct {
	DistributorID string  `json:"distributorId"`
	SKU           string  `json:"sku"`
	CoverDays     float64 `json:"coverDays"`
	Qty           int     `json:"qty"`
	Status        string  `json:"status"`
}

type Invoice struct {
	ID            string    `json:"id"`
	DistributorID string    `json:"distributorId"`
	Distributor   string    `json:"distributorName,omitempty"`
	AmountUGX     float64   `json:"amountUgx"`
	DueDate       time.Time `json:"dueDate"`
	Status        string    `json:"status"`
	OrderID       string    `json:"orderId,omitempty"`
	EFRISStatus   string    `json:"efrisStatus,omitempty"`
	URAReceipt    string    `json:"uraReceipt,omitempty"`
	DocumentURL   string    `json:"documentUrl,omitempty"`
}

type InvoiceInput struct {
	OrderID       string    `json:"orderId,omitempty"`
	DistributorID string    `json:"distributorId"`
	AmountUGX     float64   `json:"amountUgx"`
	DueDate       time.Time `json:"dueDate"`
}

type InvoicePatch struct {
	AmountUGX *float64   `json:"amountUgx,omitempty"`
	Status    string     `json:"status,omitempty"`
	DueDate   *time.Time `json:"dueDate,omitempty"`
}

type PricingTemplate struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Channel  string `json:"channel"`
	Version  string `json:"version"`
	Currency string `json:"currency"`
	Status   string `json:"status,omitempty"`
}

type PricingInput struct {
	Name     string `json:"name"`
	Channel  string `json:"channel"`
	Currency string `json:"currency"`
}

type PricingPatch struct {
	Name     string `json:"name,omitempty"`
	Channel  string `json:"channel,omitempty"`
	Currency string `json:"currency,omitempty"`
	Status   string `json:"status,omitempty"`
}

type PricingVersion struct {
	ID         string    `json:"id"`
	TemplateID string    `json:"templateId"`
	Version    string    `json:"version"`
	CreatedBy  string    `json:"createdBy,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

// JourneyAssignment binds a beat to a rep on a date with an ordered stop seq.
type JourneyAssignment struct {
	ID     string `json:"id"`
	RepID  string `json:"repId"`
	Date   string `json:"date"`
	BeatID string `json:"beatId"`
	Seq    int    `json:"seq"`
	Status string `json:"status"`
}

type JourneyAssignmentInput struct {
	RepID  string `json:"repId"`
	Date   string `json:"date"`
	BeatID string `json:"beatId"`
	Seq    int    `json:"seq,omitempty"`
}

type JourneyAssignmentPatch struct {
	BeatID string `json:"beatId,omitempty"`
	Date   string `json:"date,omitempty"`
	Status string `json:"status,omitempty"`
	Seq    *int   `json:"seq,omitempty"`
}

type ReportSchedule struct {
	ID         string     `json:"id"`
	TemplateID string     `json:"templateId,omitempty"`
	Name       string     `json:"name"`
	Cron       string     `json:"cron,omitempty"`
	Channel    string     `json:"channel"`
	Recipient  string     `json:"recipient"`
	Active     bool       `json:"active"`
	LastRunAt  *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt  *time.Time `json:"nextRunAt,omitempty"`
}

type ReportScheduleInput struct {
	TemplateID string `json:"templateId,omitempty"`
	Name       string `json:"name"`
	Cron       string `json:"cron,omitempty"`
	Channel    string `json:"channel,omitempty"`
	Recipient  string `json:"recipient"`
}

type ReportTemplate struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	DataSource string `json:"dataSource"`
	Schedule   string `json:"schedule,omitempty"`
}

type ReportRunInput struct {
	Name       string `json:"name"`
	TemplateID string `json:"templateId,omitempty"`
	EmailTo    string `json:"emailTo,omitempty"`
}

type ReportRun struct {
	JobID    string `json:"jobId"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	RowCount int    `json:"rowCount"`
	Message  string `json:"message,omitempty"`
}

type ExportInput struct {
	Page   string `json:"page"`
	Format string `json:"format,omitempty"`
}

type ExportPayload struct {
	Page        string           `json:"page"`
	Format      string           `json:"format"`
	GeneratedAt time.Time        `json:"generatedAt"`
	RowCount    int              `json:"rowCount"`
	Rows        []map[string]any `json:"rows"`
}

type KPIBoard struct {
	Period      string      `json:"period"`
	Leaderboard []RepScore  `json:"leaderboard"`
	Targets     []KPITarget `json:"targets"`
}

type RepScore struct {
	RepID   string  `json:"repId"`
	RepName string  `json:"repName"`
	Points  float64 `json:"points"`
	Rank    int     `json:"rank"`
}

type KPITarget struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Actual float64 `json:"actual"`
	Target float64 `json:"target"`
	Unit   string  `json:"unit"`
}

type AnalyticsSummary struct {
	Cohorts []CohortRow  `json:"cohorts"`
	Funnel  []FunnelStep `json:"funnel"`
}

type CohortRow struct {
	Label     string  `json:"label"`
	Outlets   int     `json:"outlets"`
	Revenue   float64 `json:"revenueUgx"`
	Retention float64 `json:"retentionPct"`
}

type FunnelStep struct {
	Stage string  `json:"stage"`
	Count int     `json:"count"`
	Rate  float64 `json:"ratePct"`
}

type Forecast struct {
	SKU         string          `json:"sku"`
	MAPE        float64         `json:"mapePct"`
	HorizonDays int             `json:"horizonDays"`
	Points      []ForecastPoint `json:"points"`
}

type ForecastPoint struct {
	Date       string  `json:"date"`
	Forecast   float64 `json:"forecast"`
	Actual     float64 `json:"actual,omitempty"`
	LowerBound float64 `json:"lowerBound,omitempty"`
	UpperBound float64 `json:"upperBound,omitempty"`
}

type FinanceSummary struct {
	ARBalanceUGX float64 `json:"arBalanceUgx"`
	DSODays      float64 `json:"dsoDays"`
	OverdueUGX   float64 `json:"overdueUgx"`
	CollectedUGX float64 `json:"collectedUgx"`
}

type ExecutionTask struct {
	ID       string   `json:"id"`
	OutletID string   `json:"outletId"`
	Type     string   `json:"type"`
	Status   string   `json:"status"`
	Detail   string   `json:"detail"`
	Photos   []string `json:"photos,omitempty"`
}

// Attachment is a stored binary object's metadata; the bytes live in the
// configured storage.Store under StorageKey.
type Attachment struct {
	ID        string `json:"id"`
	OwnerType string `json:"ownerType,omitempty"`
	OwnerID   string `json:"ownerId,omitempty"`
	// App is the frontend the file was uploaded from (its X-IAG-App header).
	// Callers without the full Distribution view see only their own app's files.
	App         string    `json:"app,omitempty"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"contentType"`
	Size        int64     `json:"size"`
	StorageKey  string    `json:"-"`
	URL         string    `json:"url"`
	UploadedBy  string    `json:"uploadedBy,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	// FolderID is the folder the file sits in ("" = none); FolderName is for
	// display, ids are never shown.
	FolderID   string `json:"folderId"`
	FolderName string `json:"folderName"`
}

// Folder is a named place for files, private to the app that made it.
type Folder struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ParentID    string    `json:"parentId"`
	ParentName  string    `json:"parentName"`
	Description string    `json:"description"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	FileCount   int       `json:"fileCount"`
	FolderCount int       `json:"folderCount"`
}

type SearchResult struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Sub   string `json:"sub"`
	Page  string `json:"page"`
	ID    string `json:"id,omitempty"`
}

type ListMeta struct {
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

type PageInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
