package store

import (
	"context"
	"errors"
	"testing"

	"github.com/iag/dms/backend/internal/models"
)

func TestLinkAttachmentsMemory(t *testing.T) {
	checkLinkAttachments(t, NewMemoryWith(Fixture{}))
}

func TestLinkAttachmentsLive(t *testing.T) {
	pool := testPool(t)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM dms_attachments WHERE owner_type = 'link-test'`)
	})
	checkLinkAttachments(t, New(pool))
}

func checkLinkAttachments(t *testing.T, r *Repository) {
	t.Helper()
	const kind = "link-test"
	file := func(app, owner string) string {
		t.Helper()
		a, err := r.CreateAttachment(models.Attachment{
			OwnerType: kind, OwnerID: owner, App: app, Filename: "f.pdf",
			ContentType: "application/pdf", StorageKey: "att/test/f",
		})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	held := func(app, owner string) []string {
		t.Helper()
		items, err := r.ListAttachments(app, kind, owner)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(items))
		for _, a := range items {
			ids = append(ids, a.ID)
		}
		return ids
	}

	first, second := file("iag-fleet", "pending-1"), file("iag-fleet", "")
	other, foreign := file("iag-fleet", "V-2"), file("iag-hr", "pending-2")

	got, err := r.LinkAttachments("iag-fleet", kind, "V-1", []string{first, second, first, " "}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != first || got[1].ID != second || got[0].OwnerID != "V-1" {
		t.Fatalf("linked = %+v, want both files, oldest first", got)
	}
	// Saving again with the same files changes nothing.
	if got, err = r.LinkAttachments("iag-fleet", kind, "V-1", []string{first, second}, nil); err != nil || len(got) != 2 {
		t.Fatalf("relink = %+v, %v", got, err)
	}

	// Another record's file, another app's file and a missing one are refused,
	// and the rest of that request is not applied either.
	for name, id := range map[string]string{"another record's": other, "another app's": foreign, "missing": "ATT-NONE"} {
		loose := file("iag-fleet", "pending-3")
		if _, err := r.LinkAttachments("iag-fleet", kind, "V-1", []string{loose, id}, []string{first}); !errors.Is(err, ErrConflict) {
			t.Fatalf("%s file: err = %v, want ErrConflict", name, err)
		}
		if n := len(held("iag-fleet", "V-1")); n != 2 {
			t.Fatalf("%s file: record holds %d files after a refusal, want 2", name, n)
		}
	}
	if ids := held("iag-fleet", "V-2"); len(ids) != 1 {
		t.Fatalf("other record holds %v, want its file", ids)
	}

	// Taken off, kept, and free to be tied again. Another record's file cannot
	// be taken off through this one.
	got, err = r.LinkAttachments("iag-fleet", kind, "V-1", nil, []string{first, other})
	if err != nil || len(got) != 1 || got[0].ID != second {
		t.Fatalf("after removal = %+v, %v", got, err)
	}
	if ids := held("iag-fleet", "V-2"); len(ids) != 1 {
		t.Fatalf("other record lost its file: %v", ids)
	}
	if a, err := r.GetAttachment(first); err != nil || a.OwnerID != "removed-V-1" {
		t.Fatalf("removed file = %+v, %v; want it kept", a, err)
	}
	if got, err = r.LinkAttachments("iag-fleet", kind, "V-3", []string{first}, nil); err != nil || len(got) != 1 {
		t.Fatalf("tie a removed file = %+v, %v", got, err)
	}

	for _, bad := range [][3]string{{"", kind, "V-1"}, {"iag-fleet", "", "V-1"}, {"iag-fleet", kind, ""}} {
		if _, err := r.LinkAttachments(bad[0], bad[1], bad[2], nil, []string{second}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%q: err = %v, want ErrInvalidInput", bad, err)
		}
	}
}
