package models

import "time"

// Whose sales a distributor makes.
const (
	SalesOwn         = "own"         // IAG's own sales: they go to Finance
	SalesIndependent = "independent" // the distributor's own business: reports only
)

// SalesSettings are the choices Distribution's admins make about tax and
// Finance. No rate, code, account or owner is fixed in the program.
type SalesSettings struct {
	// TaxFromFinance works out invoice tax from Finance's tax codes. Off, the
	// tax typed on the invoice is kept as it is.
	TaxFromFinance bool `json:"taxFromFinance"`
	// DefaultTaxCode is used for a product Finance has no tax code on. Empty:
	// such a product cannot be invoiced until Finance gives it one.
	DefaultTaxCode string `json:"defaultTaxCode"`
	// PricesIncludeTax must be chosen before tax is switched on.
	PricesIncludeTax *bool `json:"pricesIncludeTax"`
	// SendToFinance sends IAG's own sales, their payments and returns.
	SendToFinance bool `json:"sendToFinance"`
	// FinanceFrom (YYYY-MM-DD): invoices dated before it are not sent.
	FinanceFrom string `json:"financeFrom"`
	// DefaultSalesOwner applies to a distributor that does not say.
	DefaultSalesOwner string `json:"defaultSalesOwner"`
	// PaymentAccounts is the Finance cash or bank account (code or name) each
	// payment method is received into. Sales paid by a
	// method left out wait until one is chosen.
	PaymentAccounts map[string]string `json:"paymentAccounts"`

	UpdatedBy string     `json:"updatedBy,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// TaxCode is one of Finance's tax codes. RatePct is a percentage (18 = 18%).
type TaxCode struct {
	Code    string  `json:"code"`
	Name    string  `json:"name"`
	RatePct float64 `json:"ratePct"`
}

// FinanceSale is what Finance was last told about an invoice.
type FinanceSale struct {
	InvoiceID    string     `json:"invoiceId"`
	Status       string     `json:"status"`
	Reason       string     `json:"reason,omitempty"`
	CustomerCode string     `json:"customerCode,omitempty"`
	Digest       string     `json:"-"`
	Revision     int64      `json:"-"`
	SentAt       *time.Time `json:"sentAt,omitempty"`
}

// FinanceSaleState is the whole of one sale as it stands: the invoice, its
// live payments and its credited returns. Finance makes its books match it, so
// a repeated or late message changes nothing (Revision only ever grows).
type FinanceSaleState struct {
	ID           string               `json:"id"`
	Revision     int64                `json:"revision"`
	CustomerCode string               `json:"customerCode"`
	Description  string               `json:"description"`
	Date         string               `json:"date"`
	DueDate      string               `json:"dueDate,omitempty"`
	Currency     string               `json:"currency"`
	Void         bool                 `json:"void"`
	Total        float64              `json:"total"`
	Tax          float64              `json:"tax"`
	Lines        []FinanceSaleLine    `json:"lines"`
	Payments     []FinanceSalePayment `json:"payments"`
	Credits      []FinanceSaleCredit  `json:"credits"`
}

type FinanceSaleLine struct {
	ItemCode string  `json:"itemCode"`
	TaxCode  string  `json:"taxCode,omitempty"`
	Net      float64 `json:"net"`
	Tax      float64 `json:"tax"`
}

type FinanceSalePayment struct {
	ID          string  `json:"id"`
	Date        string  `json:"date"`
	Amount      float64 `json:"amount"`
	Method      string  `json:"method"`
	CashAccount string  `json:"cashAccount,omitempty"`
}

type FinanceSaleCredit struct {
	ID       string  `json:"id"`
	Date     string  `json:"date"`
	ItemCode string  `json:"itemCode,omitempty"`
	Amount   float64 `json:"amount"`
	Tax      float64 `json:"tax"`
	Reason   string  `json:"reason,omitempty"`
}
