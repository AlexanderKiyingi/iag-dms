package store

import (
	"context"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

// The app an attachment came from round-trips through Postgres and filters
// lists, so one app's staff never list another app's files.
func TestAttachmentAppScopeLive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	r := New(pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM dms_attachments WHERE owner_type = 'app-scope-test'`)
	})
	for _, app := range []string{"iag-fleet", "iag-hr"} {
		if _, err := r.CreateAttachment(models.Attachment{
			OwnerType: "app-scope-test", App: app, Filename: app + ".pdf",
			ContentType: "application/pdf", StorageKey: "att/test/" + app,
		}); err != nil {
			t.Fatal(err)
		}
	}
	fleet, err := r.ListAttachments("iag-fleet", "app-scope-test", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet) != 1 || fleet[0].App != "iag-fleet" {
		t.Fatalf("fleet list = %+v, want the one fleet file", fleet)
	}
	all, err := r.ListAttachments("", "app-scope-test", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("unscoped list = %d files, want 2", len(all))
	}
	got, err := r.GetAttachment(fleet[0].ID)
	if err != nil || got.App != "iag-fleet" {
		t.Fatalf("get = %+v, %v", got, err)
	}
}
