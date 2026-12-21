package agentboard

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"crow/tui/internal/safeio"
)

func writeBodyFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readBodyFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUpdateBodyReplacesWholeBodyAndPreservesFrontMatterAndCRLF(t *testing.T) {
	dir := t.TempDir()
	notePath := filepath.Join(dir, "Plan.md")
	front := "---\r\ntitle: Plan\r\nstatus: work\r\ncustom: {a: 1}\r\n# keep this comment\r\n---\r\n"
	original := front + "# Plan\r\n\r\nOriginal body.\r\n"
	writeBodyFixture(t, notePath, original)
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		t.Fatal(err)
	}
	guardCalls := 0
	result, err := UpdateBody(BodyRequest{
		NotePath: notePath,
		Body:     "# Plan\n\nReplacement body.\n\n- [ ] Check\n",
		Expected: snapshot.Revision,
		Guard: func(string) error {
			guardCalls++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("body update reported no change")
	}
	want := front + "# Plan\r\n\r\nReplacement body.\r\n\r\n- [ ] Check\r\n"
	if got := readBodyFixture(t, notePath); got != want {
		t.Fatalf("updated note = %q, want %q", got, want)
	}
	if result.NotePath != notePath {
		t.Fatalf("note path = %q", result.NotePath)
	}
	if result.Snapshot.Revision != (safeio.Revision(sha256.Sum256([]byte(want)))) {
		t.Fatalf("result revision = %s", result.Snapshot.Revision)
	}
	if guardCalls != 2 {
		t.Fatalf("guard calls = %d, want before-read and before-save checks", guardCalls)
	}
}

func TestUpdateBodySupportsNoFrontMatterEmptyBodyAndIdempotentEquivalentText(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "Plain.md")
	writeBodyFixture(t, plain, "old line\r\nsecond\r\n")
	snapshot, err := safeio.Read(plain)
	if err != nil {
		t.Fatal(err)
	}
	result, err := UpdateBody(BodyRequest{NotePath: plain, Body: "new line\nnew second\n", Expected: snapshot.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || readBodyFixture(t, plain) != "new line\r\nnew second\r\n" {
		t.Fatalf("plain update changed=%v text=%q", result.Changed, readBodyFixture(t, plain))
	}
	// The same logical body with LF line endings is an idempotent no-op.
	snapshot, err = safeio.Read(plain)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	result, err = UpdateBody(BodyRequest{
		NotePath: plain, Body: "new line\nnew second\n", Expected: snapshot.Revision,
		Guard: func(string) error { calls++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Changed || result.Snapshot.Revision != snapshot.Revision {
		t.Fatalf("equivalent body changed=%v revision=%s", result.Changed, result.Snapshot.Revision)
	}
	if calls != 1 {
		t.Fatalf("guard calls for no-op = %d, want 1", calls)
	}

	// Empty body is valid and leaves only the exact front matter block.
	withFront := filepath.Join(dir, "Front.md")
	front := "---\ntitle: Empty\n---\n"
	writeBodyFixture(t, withFront, front+"some body\n")
	snapshot, err = safeio.Read(withFront)
	if err != nil {
		t.Fatal(err)
	}
	result, err = UpdateBody(BodyRequest{NotePath: withFront, Body: "", Expected: snapshot.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || readBodyFixture(t, withFront) != front {
		t.Fatalf("empty body changed=%v text=%q", result.Changed, readBodyFixture(t, withFront))
	}
}

func TestUpdateBodyRequiresExpectedRevisionAndRejectsStaleOrConcurrentChanges(t *testing.T) {
	dir := t.TempDir()
	notePath := filepath.Join(dir, "Plan.md")
	original := "---\r\ntitle: Plan\r\n---\r\nold\r\n"
	writeBodyFixture(t, notePath, original)
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateBody(BodyRequest{NotePath: notePath, Body: "new\n"}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "revision") {
		t.Fatalf("missing expected revision error = %v", err)
	}
	if got := readBodyFixture(t, notePath); got != original {
		t.Fatalf("missing revision changed note: %q", got)
	}
	stale := snapshot.Revision
	if _, err := safeio.Save(notePath, original+"external\r\n", snapshot.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateBody(BodyRequest{NotePath: notePath, Body: "new\n", Expected: stale}); !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("stale revision error = %v, want ErrChanged", err)
	}
	if got := readBodyFixture(t, notePath); got != original+"external\r\n" {
		t.Fatalf("stale update changed note: %q", got)
	}

	// An external write between the read and save is caught by safeio.Save.
	writeBodyFixture(t, notePath, original)
	snapshot, err = safeio.Read(notePath)
	if err != nil {
		t.Fatal(err)
	}
	external := original + "external-reread\r\n"
	calls := 0
	_, err = UpdateBody(BodyRequest{
		NotePath: notePath, Body: "new\n", Expected: snapshot.Revision,
		Guard: func(path string) error {
			calls++
			if calls == 2 {
				_, saveErr := safeio.Save(path, external, snapshot.Revision)
				return saveErr
			}
			return nil
		},
	})
	if !errors.Is(err, safeio.ErrChanged) {
		t.Fatalf("concurrent error = %v, want ErrChanged", err)
	}
	if got := readBodyFixture(t, notePath); got != external {
		t.Fatalf("concurrent edit was overwritten: %q", got)
	}

	// A guard failure before saving prevents the write.
	beforeGuard := readBodyFixture(t, notePath)
	snapshot, err = safeio.Read(notePath)
	if err != nil {
		t.Fatal(err)
	}
	calls = 0
	refusal := errors.New("unsaved Neovim edits")
	_, err = UpdateBody(BodyRequest{
		NotePath: notePath, Body: "blocked\n", Expected: snapshot.Revision,
		Guard: func(string) error {
			calls++
			if calls == 2 {
				return refusal
			}
			return nil
		},
	})
	if !errors.Is(err, refusal) {
		t.Fatalf("guard refusal error = %v", err)
	}
	if got := readBodyFixture(t, notePath); got != beforeGuard {
		t.Fatalf("guard refusal changed note: %q", got)
	}
}

func TestUpdateBodyRejectsMalformedFrontMatterWithoutChangingNote(t *testing.T) {
	cases := map[string]string{
		"invalid yaml":       "---\r\ntitle: [unclosed\r\n---\r\nbody\r\n",
		"unclosed block":     "---\r\ntitle: x\r\nbody\r\n",
		"non-mapping":        "---\r\n- one\r\n- two\r\n---\r\nbody\r\n",
		"duplicate property": "---\r\ntitle: one\r\ntitle: two\r\n---\r\nbody\r\n",
	}
	for name, original := range cases {
		t.Run(name, func(t *testing.T) {
			notePath := filepath.Join(t.TempDir(), "Bad.md")
			writeBodyFixture(t, notePath, original)
			snapshot, err := safeio.Read(notePath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := UpdateBody(BodyRequest{NotePath: notePath, Body: "replacement\n", Expected: snapshot.Revision}); err == nil {
				t.Fatal("malformed front matter was accepted")
			}
			if got := readBodyFixture(t, notePath); got != original {
				t.Fatalf("malformed note changed: %q", got)
			}
		})
	}
}

func TestUpdateBodyConcurrentCallsWithSameRevisionWriteExactlyOnce(t *testing.T) {
	dir := t.TempDir()
	notePath := filepath.Join(dir, "Race.md")
	writeBodyFixture(t, notePath, "---\ntitle: Race\n---\nold\n")
	snapshot, err := safeio.Read(notePath)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make([]error, 2)
	changed := make([]bool, 2)
	for index := range results {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			result, err := UpdateBody(BodyRequest{
				NotePath: notePath,
				Body:     "writer " + string(rune('A'+index)) + "\n",
				Expected: snapshot.Revision,
			})
			results[index] = err
			changed[index] = result.Changed
		}(index)
	}
	close(start)
	wg.Wait()
	successes := 0
	for index, err := range results {
		if err == nil {
			successes++
			if !changed[index] {
				t.Fatalf("successful writer %d reported no change", index)
			}
		} else if !errors.Is(err, safeio.ErrChanged) {
			t.Fatalf("writer %d error = %v, want ErrChanged", index, err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful writers = %d, want exactly one; errors=%v", successes, results)
	}
}
