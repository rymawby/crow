package vaults

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestIndexesOnlyMarkdownAndSkipsHiddenAndSymlinks(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	hidden := filepath.Join(root, ".obsidian")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hidden, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(nested, "Note.md"), "note")
	write(t, filepath.Join(root, "ignore.txt"), "other")
	write(t, filepath.Join(hidden, "Hidden.md"), "hidden")
	if err := os.Symlink(filepath.Join(nested, "Note.md"), filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}
	got, err := IndexFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || filepath.Base(got[0]) != "Note.md" {
		t.Errorf("index = %#v, want only nested/Note.md", got)
	}
}

func TestResolutionGivesOriginVaultPrecedence(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault-a")
	other := filepath.Join(t.TempDir(), "vault-b")
	candidates := []string{
		filepath.Join(other, "nested", "Note.md"),
		filepath.Join(root, "nested", "Note.md"),
		filepath.Join(other, "Other.md"),
	}
	index := NewIndex(candidates, []string{root, other})
	current := filepath.Join(root, "Board.md")
	refs := ParseReferences("[[nested/Note#Section|Alias]] [[Other]] [[Missing]]")
	if len(refs) != 3 {
		t.Fatalf("references = %#v, want three", refs)
	}
	if refs[0].Label != "Alias" || refs[0].Fragment != "Section" {
		t.Errorf("first reference = %#v", refs[0])
	}
	if got := index.Resolve(refs[0], current); got.Status != Found || got.Path != candidates[1] {
		t.Errorf("origin-priority resolution = %#v, want second candidate", got)
	}
	if got := index.Resolve(refs[1], current); got.Status != Found || got.Path != candidates[2] {
		t.Errorf("cross-vault resolution = %#v, want Other.md", got)
	}
	if got := index.Resolve(refs[2], current); got.Status != Missing {
		t.Errorf("missing resolution = %#v", got)
	}
}

func TestDuplicateNamesWithinOriginVaultAreAmbiguous(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	write(t, filepath.Join(root, "a", "Note.md"), "a")
	write(t, filepath.Join(root, "b", "Note.md"), "b")
	candidates := []string{filepath.Join(root, "a", "Note.md"), filepath.Join(root, "b", "Note.md")}
	index := NewIndex(candidates, []string{root})
	ref, ok := first(ParseReferences("[[Note]]"))
	if !ok {
		t.Fatal("expected a reference")
	}
	if got := index.Resolve(ref, filepath.Join(root, "Board.md")); got.Status != Ambiguous {
		t.Errorf("resolution = %#v, want ambiguous", got)
	}
}

func TestEmbeddedReferencesAndEmptyTarget(t *testing.T) {
	refs := ParseReferences("![[work/Other#^task|A card]] and [[#Local heading]]")
	if len(refs) != 2 {
		t.Fatalf("references = %#v", refs)
	}
	if !refs[0].Embedded || refs[0].Label != "A card" || refs[0].Fragment != "^task" {
		t.Errorf("embed = %#v", refs[0])
	}
	if refs[1].Target != "" || refs[1].Fragment != "Local heading" {
		t.Errorf("local reference = %#v", refs[1])
	}
	root := t.TempDir()
	current := filepath.Join(root, "Board.md")
	write(t, current, "board")
	index := NewIndex([]string{current}, []string{root})
	if got := index.Resolve(refs[1], current); got.Status != Found {
		t.Errorf("local reference resolution = %#v, want current file", got)
	}
}

func TestExcerptsForHeadingsAndBlocks(t *testing.T) {
	if got, ok := Excerpt("^task", "## Do\n- [ ] Important ^task\n"); !ok || got != "- [ ] Important" {
		t.Errorf("block excerpt = %q, %v", got, ok)
	}
	if got, ok := Excerpt("Do", "## Do\n- [ ] Important\n## Done\n- [x] End"); !ok || got != "## Do\n- [ ] Important" {
		t.Errorf("heading excerpt = %q, %v", got, ok)
	}
	if _, ok := Excerpt("^missing", "text"); ok {
		t.Error("missing block should not resolve")
	}
	if got, ok := Excerpt("", "text"); !ok || got != "text" {
		t.Errorf("empty fragment = %q, %v", got, ok)
	}
}

func TestAmbiguousCandidatesKeepPrecedenceAndStableOrder(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vault")
	other := filepath.Join(t.TempDir(), "other")
	candidates := []string{
		filepath.Join(root, "zeta", "Note.md"),
		filepath.Join(other, "middle", "Note.md"),
		filepath.Join(root, "alpha", "Note.md"),
	}
	index := NewIndex(candidates, []string{root, other})
	ref, ok := first(ParseReferences("[[Note]]"))
	if !ok {
		t.Fatal("expected a reference")
	}
	local := index.Candidates(ref, filepath.Join(root, "Board.md"))
	if len(local) != 2 || filepath.Base(filepath.Dir(local[0])) != "alpha" || filepath.Base(filepath.Dir(local[1])) != "zeta" {
		t.Fatalf("origin candidates = %#v, want alpha then zeta", local)
	}
	across := index.Candidates(ref, filepath.Join(t.TempDir(), "Outside.md"))
	expected := append([]string(nil), candidates...)
	sort.Slice(expected, func(left, right int) bool {
		return strings.ToLower(filepath.ToSlash(expected[left])) < strings.ToLower(filepath.ToSlash(expected[right]))
	})
	if len(across) != 3 {
		t.Fatalf("cross-vault candidates = %#v, want all three", across)
	}
	for index := range expected {
		if across[index] != expected[index] {
			t.Fatalf("cross-vault candidates = %#v, want stable path order %#v", across, expected)
		}
	}
	if got := index.Candidates(Reference{Target: "Missing"}, filepath.Join(root, "Board.md")); got != nil {
		t.Errorf("missing candidates = %#v, want none", got)
	}
}

func TestFragmentLineLocatesHeadingsAndBlocks(t *testing.T) {
	source := "# Target\r\nIntro\r\n## Details\r\nBody ^anchor\r\n"
	if line, ok := FragmentLine("Details", source); !ok || line != 2 {
		t.Errorf("heading line = %d, %v; want 2", line, ok)
	}
	if line, ok := FragmentLine("^anchor", source); !ok || line != 3 {
		t.Errorf("block line = %d, %v; want 3", line, ok)
	}
	if _, ok := FragmentLine("^missing", source); ok {
		t.Error("missing block was located")
	}
	if _, ok := FragmentLine("Missing", source); ok {
		t.Error("missing heading was located")
	}
	if line, ok := FragmentLine("", source); !ok || line != 0 {
		t.Errorf("empty fragment line = %d, %v; want the top", line, ok)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func first(refs []Reference) (Reference, bool) {
	if len(refs) == 0 {
		return Reference{}, false
	}
	return refs[0], true
}
