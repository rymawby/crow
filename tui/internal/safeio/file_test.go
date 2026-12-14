package safeio

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveRejectsExternalChangeAndPreservesBothVersions(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	initial, err := Read(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("external"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(file, "draft", initial.Revision); err == nil {
		t.Fatal("expected a stale revision to be rejected")
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "external" {
		t.Errorf("disk = %q, want external", got)
	}
}

func TestSecondExternalChangeAfterReconciliationStillBlocksSave(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	compared, err := Read(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(file, "reconciled draft", compared.Revision); err == nil {
		t.Fatal("expected the second external change to block the save")
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second" {
		t.Errorf("disk = %q, want second", got)
	}
}

func TestSavingEmptyFileChangesOnlySelectedTarget(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.md")
	second := filepath.Join(dir, "second.md")
	if err := os.WriteFile(first, []byte("first\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("second\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baseline, err := Read(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(first, "", baseline.Revision); err != nil {
		t.Fatal(err)
	}
	firstBytes, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(firstBytes) != 0 {
		t.Errorf("first = %q, want empty", firstBytes)
	}
	secondBytes, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(secondBytes) != "second\r\n" {
		t.Errorf("second = %q, want unchanged", secondBytes)
	}
}

func TestAtomicSavePreservesFilePermissions(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("original"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	baseline, err := Read(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(file, "changed", baseline.Revision); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o640 {
		t.Errorf("permissions = %o, want 640", got)
	}
}

func TestCRLFIsPreservedWhenEditorUsesLF(t *testing.T) {
	cases := []struct{ draft, baseline, want string }{
		{"one\ntwo\n", "one\r\nold\r\n", "one\r\ntwo\r\n"},
		{"one\ntwo\n", "one\nold\n", "one\ntwo\n"},
		{"one\nchanged\nthree\n", "one\r\ntwo\nthree\r", "one\r\nchanged\r\nthree\r"},
		{"one\ntwo\n", "one\rold\r", "one\rtwo\r"},
	}
	for _, tc := range cases {
		if got := PreservingLineEndings(tc.draft, tc.baseline); got != tc.want {
			t.Errorf("PreservingLineEndings(%q, %q) = %q, want %q", tc.draft, tc.baseline, got, tc.want)
		}
	}
	if !EquivalentEditorText("one\ntwo\n", "one\r\ntwo\r\n") {
		t.Error("line-ending-only changes should be equivalent")
	}
	if EquivalentEditorText("one\nchanged\n", "one\r\ntwo\r\n") {
		t.Error("content changes must not be equivalent")
	}
}

func TestLargeFileIsRejectedBeforeReading(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "large.md")
	handle, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.Truncate(5<<20 + 1); err != nil {
		t.Fatal(err)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file); err != ErrLargeFile {
		t.Fatalf("error = %v, want ErrLargeFile", err)
	}
}

func TestRevisionIsSHA256OfBytes(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(file)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != sha256.Sum256([]byte("hello")) {
		t.Errorf("revision = %x, want sha256 of content", got.Revision)
	}
}

func TestCooperatingSavesSerializeAroundOneTarget(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.md")
	if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	baseline, err := Read(file)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Save(file, "held", baseline.Revision)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("save did not wait for the held lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("save after unlock: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("save did not resume after unlock")
	}
}

func TestSaveRejectsInvalidUTF8WithoutReplacingSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(path, "\xff", original.Revision); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("Save returned %v, want ErrInvalidUTF8", err)
	}
}
