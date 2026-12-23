package financeclient

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// CreditCheckRequest is the body of Finance's credit-check
// (POST /v1/ar/customers/{code}/credit-check).
type CreditCheckRequest struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency,omitempty"`
	Source   string `json:"source"`
	OrderRef string `json:"orderRef,omitempty"`
	// RaisedBy is the person taking the order; they can never allow it over the limit.
	RaisedBy string `json:"raisedBy,omitempty"`
}

// CreditCheckResult is the part of Finance's answer DMS reads. A check does not
// record the order and does not use up an override.
type CreditCheckResult struct {
	Enabled    bool   `json:"enabled"`
	Allowed    bool   `json:"allowed"`
	OverLimit  bool   `json:"overLimit"`
	Overridden bool   `json:"overridden"`
	Message    string `json:"message"`
}

// CreditCheck asks Finance whether an order fits the customer's credit limit,
// honouring a per-order override. Any error (including Finance being down)
// means the answer is unknown.
func (c *Client) CreditCheck(ctx context.Context, customerCode string, in CreditCheckRequest) (CreditCheckResult, error) {
	var out CreditCheckResult
	if !c.Enabled() {
		return out, ErrNotConfigured
	}
	code := strings.TrimSpace(customerCode)
	if code == "" {
		return out, fmt.Errorf("credit check: customer code required")
	}
	if err := c.postJSON(ctx, "/v1/ar/customers/"+url.PathEscape(code)+"/credit-check", in, &out); err != nil {
		return CreditCheckResult{}, fmt.Errorf("finance credit check: %w", err)
	}
	return out, nil
}
