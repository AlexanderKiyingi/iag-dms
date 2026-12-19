package financeclient

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Customer is one of Finance's customers: a business IAG invoices. Finance
// owns them (decision C1); DMS only refers to one by its code.
type Customer struct {
	ID       string `json:"id"`
	Code     string `json:"code"`
	Name     string `json:"name"`
	Currency string `json:"currency,omitempty"`
	Active   bool   `json:"active"`
}

// ErrNotConfigured: DMS has no Finance address, so a customer code cannot be
// checked.
var ErrNotConfigured = errors.New("finance is not connected")

// ListCustomers reads Finance's active customers (GET /v1/customers).
func (c *Client) ListCustomers(ctx context.Context) ([]Customer, error) {
	if !c.Enabled() {
		return nil, ErrNotConfigured
	}
	var out struct {
		Items []Customer `json:"items"`
	}
	if err := c.getJSON(ctx, "/v1/customers", &out); err != nil {
		return nil, fmt.Errorf("list finance customers: %w", err)
	}
	if out.Items == nil {
		out.Items = []Customer{}
	}
	return out.Items, nil
}

// FindCustomer returns Finance's active customer with this code (case and
// outer spaces ignored), or ok=false when Finance has none.
func (c *Client) FindCustomer(ctx context.Context, code string) (Customer, bool, error) {
	want := strings.TrimSpace(code)
	customers, err := c.ListCustomers(ctx)
	if err != nil {
		return Customer{}, false, err
	}
	for _, cu := range customers {
		if strings.EqualFold(strings.TrimSpace(cu.Code), want) {
			return cu, true, nil
		}
	}
	return Customer{}, false, nil
}
