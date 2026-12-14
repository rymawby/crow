package linkage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeResolver struct {
	path string
	err  error
	seen []string
}

func (f *fakeResolver) ResolveBookmark(data string) (string, error) {
	f.seen = append(f.seen, data)
	return f.path, f.err
}

func TestDescribeWithResolvesABookmarkOnlyWhenTheStoredPathIsGone(t *testing.T) {
	dir := t.TempDir()
	moved := filepath.Join(dir, "moved.pdf")
	if err := os.WriteFile(moved, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	reference := Reference{PluginID: "finder", Payload: map[string]string{
		"path":     filepath.Join(dir, "old.pdf"),
		"bookmark": "Ym9va21hcms=",
	}}
	resolver := &fakeResolver{path: moved}
	got := DescribeWith(reference, resolver)
	if !got.Available || got.Reference.Payload["path"] != moved {
		t.Errorf("resolved = %#v, want the moved path", got)
	}
	if len(resolver.seen) != 1 || resolver.seen[0] != "Ym9va21hcms=" {
		t.Errorf("resolver calls = %v", resolver.seen)
	}
	opener := &recordingOpener{}
	if err := OpenWith(got, opener, resolver); err != nil {
		t.Fatal(err)
	}
	if len(opener.calls) != 1 || opener.calls[0] != "path:"+moved {
		t.Errorf("open calls = %v", opener.calls)
	}
}

func TestBookmarkFailuresAndMissingPathsAreActionable(t *testing.T) {
	missing := Reference{PluginID: "finder", Payload: map[string]string{
		"path":     "/no/such/file.pdf",
		"bookmark": "Ym9va21hcms=",
	}}
	got := DescribeWith(missing, &fakeResolver{err: errors.New("bookmark data was stale")})
	if got.Available || got.Problem == "" {
		t.Fatalf("stale bookmark = %#v", got)
	}
	for _, want := range []string{"bookmark", "relink"} {
		if !strings.Contains(strings.ToLower(got.Problem), want) {
			t.Errorf("problem = %q, want %q", got.Problem, want)
		}
	}

	open, err := ResolveURLWith(MakeOpenURL(testUUID), []Entry{{ID: testUUID, Reference: missing}}, &fakeResolver{err: errors.New("stale")})
	if err != nil {
		t.Fatal(err)
	}
	if open.Available || open.Problem == "" {
		t.Errorf("ResolveURLWith = %#v", open)
	}

	bookmarkOnly := Reference{PluginID: "finder", Payload: map[string]string{"bookmark": "Ym9va21hcms="}}
	got = DescribeWith(bookmarkOnly, nil)
	if got.Available || !strings.Contains(strings.ToLower(got.Problem), "bookmark") {
		t.Errorf("bookmark-only = %#v", got)
	}
}

func TestRelinkKeepsUUIDAndLoopsButReplacesTheStoredTarget(t *testing.T) {
	dir := t.TempDir()
	newPath := filepath.Join(dir, "current.md")
	if err := os.WriteFile(newPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	history := []Entry{{
		ID: testUUID,
		Reference: Reference{PluginID: "finder", Payload: map[string]string{
			"path":     filepath.Join(dir, "gone.md"),
			"bookmark": "Ym9va21hcms=",
		}},
		LinkedIDs: []string{"B3B2C1D0-0000-0000-0000-000000000001"},
	}}
	updated, err := Relink(history, testUUID, newPath)
	if err != nil {
		t.Fatal(err)
	}
	if updated[0].ID != testUUID || len(updated[0].LinkedIDs) != 1 {
		t.Errorf("identity changed: %#v", updated[0])
	}
	if updated[0].Reference.Payload["path"] != newPath || updated[0].Reference.Payload["bookmark"] != "" {
		t.Errorf("relinked reference = %#v", updated[0].Reference)
	}
	if got := Describe(updated[0].Reference); !got.Available {
		t.Errorf("relinked reference is unavailable: %#v", got)
	}
	if _, err := Relink(history, testUUID, filepath.Join(dir, "absent.md")); err == nil {
		t.Error("relink accepted a file that does not exist")
	}
	if _, err := Relink(history, "AAAAAAAA-0000-0000-0000-000000000000", newPath); err == nil {
		t.Error("relink accepted an unknown entry")
	}
}
