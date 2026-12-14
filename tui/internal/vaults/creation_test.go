package vaults

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestMissingNestedTargetCreatesAnEmptyFileAndReusesIt(t *testing.T) {
	root := canonicalPath(t.TempDir())
	ref := Reference{Target: "Projects/New note"}
	path, created, err := CreateMissingTarget(ref, root)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("the first activation should create the target")
	}
	want := filepath.Join(root, "Projects", "New note.md")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("target content = %q, want empty", data)
	}
	again, createdAgain, err := CreateMissingTarget(ref, root)
	if err != nil {
		t.Fatal(err)
	}
	if createdAgain || again != path {
		t.Fatalf("second activation = %q created=%v, want reuse", again, createdAgain)
	}
}

func TestCreationDoesNotTouchTheSourceNote(t *testing.T) {
	root := canonicalPath(t.TempDir())
	source := filepath.Join(root, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Projects/New note]]\n"
	write(t, source, original)
	if _, _, err := CreateMissingTarget(Reference{Target: "Projects/New note"}, root); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatal("creating a missing target must not rewrite the containing note")
	}
}

func TestExistingTargetIsNeverOverwritten(t *testing.T) {
	root := canonicalPath(t.TempDir())
	target := filepath.Join(root, "Existing.md")
	write(t, target, "keep me")
	path, created, err := CreateMissingTarget(Reference{Target: "Existing"}, root)
	if err != nil {
		t.Fatal(err)
	}
	if created || path != target {
		t.Fatalf("existing target = %q created=%v", path, created)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep me" {
		t.Fatal("an existing target was overwritten")
	}
}

func TestAbsoluteEscapingAndSchemeTargetsAreRejected(t *testing.T) {
	root := canonicalPath(t.TempDir())
	for _, target := range []string{
		"/etc/passwd",
		"../Outside",
		"Projects/../../Outside",
		"~/Outside",
		`Projects\Outside`,
		"https://example.com/Note",
		"",
		"a//b",
		"./a",
		"a/.",
		"a/..",
		"a\x00b",
	} {
		if _, err := TargetPath(Reference{Target: target}, root); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("TargetPath(%q) error = %v, want ErrUnsafeTarget", target, err)
		}
		if _, _, err := CreateMissingTarget(Reference{Target: target}, root); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("CreateMissingTarget(%q) error = %v, want ErrUnsafeTarget", target, err)
		}
	}
}

func TestSymlinkAncestorsAndTargetsCannotEscapeTheRoot(t *testing.T) {
	root := canonicalPath(t.TempDir())
	outside := canonicalPath(t.TempDir())
	write(t, filepath.Join(outside, "Secret.md"), "secret")
	if err := os.MkdirAll(filepath.Join(root, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "Secret.md"), filepath.Join(root, "Linked.md")); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"escape/New note", "Linked"} {
		if _, err := TargetPath(Reference{Target: target}, root); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("TargetPath(%q) error = %v, want ErrUnsafeTarget", target, err)
		}
		if _, _, err := CreateMissingTarget(Reference{Target: target}, root); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("CreateMissingTarget(%q) error = %v, want ErrUnsafeTarget", target, err)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "New note.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a symlink escape must not create a file outside the root")
	}
}

func TestTargetPathAddsOneMarkdownExtensionAndDecodesEscapes(t *testing.T) {
	root := canonicalPath(t.TempDir())
	cases := map[string]string{
		"Projects/New note":    "Projects/New note.md",
		"Projects/New note.md": "Projects/New note.md",
		"Projects/New%20note":  "Projects/New note.md",
		"Top":                  "Top.md",
	}
	for target, suffix := range cases {
		got, err := TargetPath(Reference{Target: target}, root)
		if err != nil {
			t.Errorf("TargetPath(%q): %v", target, err)
			continue
		}
		if want := filepath.Join(root, filepath.FromSlash(suffix)); got != want {
			t.Errorf("TargetPath(%q) = %q, want %q", target, got, want)
		}
	}
}

func TestEnclosingVaultPrefersTheNearestObsidianRoot(t *testing.T) {
	outer := filepath.Join(t.TempDir(), "Outer")
	inner := filepath.Join(outer, "Inner")
	if err := os.MkdirAll(filepath.Join(outer, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(inner, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inner, "Board.md"), "board")
	got, ok := EnclosingVault(filepath.Join(inner, "Board.md"))
	if !ok {
		t.Fatal("expected an enclosing vault")
	}
	if canonicalPath(got) != canonicalPath(inner) {
		t.Fatalf("vault = %q, want innermost %q", got, inner)
	}
	if _, ok := EnclosingVault(filepath.Join(t.TempDir(), "Note.md")); ok {
		t.Fatal("a file outside a vault must not report one")
	}
}

func TestCreationRootChoosesVaultAuthorizedRootOrFallback(t *testing.T) {
	vault := filepath.Join(t.TempDir(), "Vault")
	nested := filepath.Join(vault, "Nested")
	authorized := filepath.Join(t.TempDir(), "Authorized")
	fallback := filepath.Join(t.TempDir(), "Capture")
	for _, dir := range []string{filepath.Join(vault, ".obsidian"), nested, authorized, fallback} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(nested, "Board.md"), "board")
	write(t, filepath.Join(authorized, "Note.md"), "note")

	got, err := CreationRoot(filepath.Join(nested, "Board.md"), []string{authorized}, fallback)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalPath(got) != canonicalPath(vault) {
		t.Fatalf("creation root = %q, want enclosing vault %q", got, vault)
	}
	got, err = CreationRoot(filepath.Join(authorized, "Note.md"), []string{authorized}, fallback)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalPath(got) != canonicalPath(authorized) {
		t.Fatalf("creation root = %q, want authorized %q", got, authorized)
	}
	outside := filepath.Join(t.TempDir(), "Elsewhere.md")
	write(t, outside, "note")
	got, err = CreationRoot(outside, []string{authorized}, fallback)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalPath(got) != canonicalPath(fallback) {
		t.Fatalf("creation root = %q, want fallback %q", got, fallback)
	}
	if _, err := CreationRoot(outside, nil, ""); !errors.Is(err, ErrNoCreationRoot) {
		t.Fatalf("error = %v, want ErrNoCreationRoot", err)
	}
}

func TestOwningRootUsesTheLongestContainingAuthorizedRoot(t *testing.T) {
	outer := filepath.Join(t.TempDir(), "Vault")
	inner := filepath.Join(outer, "Projects")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inner, "Note.md"), "note")
	got, ok := OwningRoot(filepath.Join(inner, "Note.md"), []string{outer, inner})
	if !ok || canonicalPath(got) != canonicalPath(inner) {
		t.Fatalf("owning root = %q, %v, want %q", got, ok, inner)
	}
	if _, ok := OwningRoot(filepath.Join(t.TempDir(), "Other.md"), []string{outer}); ok {
		t.Fatal("an unrelated file must not have an owning root")
	}
}

func TestConcurrentCreationDoesNotOverwriteOrDuplicateContent(t *testing.T) {
	root := canonicalPath(t.TempDir())
	ref := Reference{Target: "Projects/Shared"}
	const workers = 8
	var wg sync.WaitGroup
	created := make(chan bool, workers)
	paths := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			path, made, err := CreateMissingTarget(ref, root)
			if err != nil {
				t.Errorf("create: %v", err)
				return
			}
			created <- made
			paths <- path
		}()
	}
	wg.Wait()
	close(created)
	close(paths)
	total := 0
	first := ""
	for made := range created {
		if made {
			total++
		}
	}
	for path := range paths {
		if first == "" {
			first = path
		} else if path != first {
			t.Fatalf("paths differ: %q and %q", first, path)
		}
	}
	if total != 1 {
		t.Fatalf("created counts = %d, want exactly one creator", total)
	}
	data, err := os.ReadFile(filepath.Join(root, "Projects", "Shared.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("content = %q, want empty", data)
	}
}

func TestCreateMissingTargetForUsesTheOwningVaultRoot(t *testing.T) {
	vault := canonicalPath(filepath.Join(t.TempDir(), "Vault"))
	fallback := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vault, ".obsidian"), 0o700); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(vault, "Board.md")
	write(t, board, "board")
	path, created, err := CreateMissingTargetFor(board, Reference{Target: "Projects/New note"}, nil, fallback)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected the owning-vault target to be created")
	}
	if want := canonicalPath(filepath.Join(vault, "Projects", "New note.md")); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	if _, err := os.Stat(filepath.Join(fallback, "Projects", "New note.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the fallback capture folder must not be used when an owning vault exists")
	}
	if _, _, err := CreateMissingTargetFor(board, Reference{Target: "../Outside"}, nil, fallback); !errors.Is(err, ErrUnsafeTarget) {
		t.Fatalf("escaping target error = %v, want ErrUnsafeTarget", err)
	}
}

func TestCreatedTargetResolvesThroughTheVaultIndex(t *testing.T) {
	root := canonicalPath(t.TempDir())
	board := filepath.Join(root, "Board.md")
	original := "---\nkanban-plugin: board\n---\n## Do\n- [ ] [[Projects/New note]]\n"
	write(t, board, original)
	refs := ParseReferences("[[Projects/New note]]")
	if len(refs) != 1 {
		t.Fatal("expected one reference")
	}
	created, made, err := CreateMissingTargetFor(board, refs[0], []string{root}, "")
	if err != nil || !made {
		t.Fatalf("created=%q made=%v err=%v", created, made, err)
	}
	files, err := IndexFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	resolution := NewIndex(files, []string{root}).Resolve(refs[0], board)
	if resolution.Status != Found || resolution.Path != created {
		t.Fatalf("resolution = %#v, want the created target %q", resolution, created)
	}
	data, err := os.ReadFile(board)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != original {
		t.Fatal("the containing board was rewritten")
	}
}

func TestUsableDirectory(t *testing.T) {
	if !UsableDirectory(t.TempDir()) {
		t.Fatal("an existing directory should be usable")
	}
	if UsableDirectory(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("a missing directory is not usable")
	}
	file := filepath.Join(t.TempDir(), "file.md")
	write(t, file, "x")
	if UsableDirectory(file) {
		t.Fatal("a file is not a usable directory")
	}
}

func TestMissingTargetRejectsExistingFIFOWithoutBlocking(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Pipe.md")
	if err := syscall.Mkfifo(target, 0o600); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, _, err := CreateMissingTarget(Reference{Target: "Pipe"}, root)
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("accepted a FIFO as a Markdown file")
		}
	case <-time.After(300 * time.Millisecond):
		// Release an erroneous blocking read before cleaning up the fixture.
		fd, err := syscall.Open(target, syscall.O_RDWR|syscall.O_NONBLOCK, 0)
		if err == nil {
			<-result
			_ = syscall.Close(fd)
		}
		t.Fatal("opening a wiki target blocked on a FIFO")
	}
}
