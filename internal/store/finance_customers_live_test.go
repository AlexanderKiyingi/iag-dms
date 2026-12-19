package store

import (
	"context"
	"errors"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

// Finance customer codes round-trip through Postgres on distributors and
// outlets, and one Finance customer links to one distributor only.
func TestFinanceCustomerCodesLive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM dms_outlets WHERE distributor_id IN (SELECT id FROM dms_distributors WHERE name LIKE 'FC-test %')`)
		_, _ = pool.Exec(ctx, `DELETE FROM dms_distributors WHERE name LIKE 'FC-test %'`)
	})

	a, err := r.CreateDistributor(models.DistributorInput{Name: "FC-test A", FinanceCustomerCode: "CUS-T1"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.CreateDistributor(models.DistributorInput{Name: "FC-test B"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetDistributor(a.ID); got.FinanceCustomerCode != "CUS-T1" {
		t.Fatalf("created distributor read back as %+v", got)
	}
	if _, err := r.CreateDistributor(models.DistributorInput{Name: "FC-test C", FinanceCustomerCode: "CUS-T1"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second distributor on CUS-T1: %v", err)
	}
	code := "CUS-T1"
	if _, err := r.PatchDistributor(b.ID, models.DistributorPatch{FinanceCustomerCode: &code}); !errors.Is(err, ErrConflict) {
		t.Fatalf("patch onto a taken code: %v", err)
	}
	code = "CUS-T2"
	region := "West"
	got, err := r.PatchDistributor(b.ID, models.DistributorPatch{FinanceCustomerCode: &code, Region: &region})
	if err != nil || got.FinanceCustomerCode != "CUS-T2" || got.Region != "West" || got.Name != "FC-test B" {
		t.Fatalf("patch: %+v %v", got, err)
	}
	list, _, err := r.ListDistributors(ListOpts{Q: "FC-test", Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}

	o, err := r.CreateOutlet(models.OutletInput{Name: "FC-test shop", Channel: "Bar", DistributorID: a.ID, FinanceCustomerCode: "CUS-T1"})
	if err != nil || o.FinanceCustomerCode != "CUS-T1" {
		t.Fatalf("create outlet: %+v %v", o, err)
	}
	phone := "0700"
	if o, err = r.PatchOutlet(o.ID, models.OutletPatch{Phone: &phone}); err != nil || o.FinanceCustomerCode != "CUS-T1" {
		t.Fatalf("unrelated patch: %+v %v", o, err)
	}
	empty := ""
	if o, err = r.PatchOutlet(o.ID, models.OutletPatch{FinanceCustomerCode: &empty}); err != nil || o.FinanceCustomerCode != "" {
		t.Fatalf("clear: %+v %v", o, err)
	}
	outlets, _, err := r.ListOutlets(ListOpts{Q: "FC-test", Limit: 10})
	if err != nil || len(outlets) != 1 {
		t.Fatalf("list outlets: %+v %v", outlets, err)
	}
}
