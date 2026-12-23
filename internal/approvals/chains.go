package approvals

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvor-technologies/iag-platform-go/approvalchain"
	"github.com/alvor-technologies/iag-platform-go/approvalchain/chainstore"
)

// ServiceName is what DMS's chains are stored under.
const ServiceName = "dms"

// ChainPricing decides who may approve a pricing template.
const ChainPricing = "pricing.approval"

// PermManagePricing is the permission the approval holds today.
const PermManagePricing = "dms.manage_pricing"

// Defaults are the chains as the code behaved before they were stored.
func Defaults() []chainstore.Default {
	return []chainstore.Default{{
		Chain: approvalchain.Chain{
			Key:   ChainPricing,
			Label: "Pricing approver → Approved",
			Desks: []approvalchain.Desk{{
				Key: "pricing_approver", Label: "Pricing approver",
				// Anyone who reaches the route holds the desk; the gate is the
				// permission, as it is today.
				RolePatterns: []string{".+"}, RequiredPerm: PermManagePricing,
				AllowRequester: true,
				ActionLabel:    "Approve pricing", StatusLabel: "Approved",
			}},
			TerminalLabel: "Approved",
		},
		// Prices decide what distributors are invoiced, but approving one pays
		// nobody and commits no budget: the plan's "moves money" list is
		// payments, payroll, staff money, purchase orders and disposals. Change
		// this to true to make edits to the chain wait for a second person.
		MovesMoney: false,
	}}
}

// NewStore creates the chain store, its tables, and seeds the defaults.
func NewStore(ctx context.Context, pool *pgxpool.Pool) (*chainstore.Store, error) {
	st, err := chainstore.New(pool, ServiceName, Defaults())
	if err != nil {
		return nil, err
	}
	if err := st.EnsureSchema(ctx); err != nil {
		return nil, fmt.Errorf("approval chains schema: %w", err)
	}
	if err := st.Seed(ctx); err != nil {
		return nil, fmt.Errorf("approval chains seed: %w", err)
	}
	return st, nil
}
