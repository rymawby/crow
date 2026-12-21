package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"crow/tui/internal/safeio"
)

const (
	intakeSessionClaimVersion = 1
	intakeSessionClaimMaxSize = 64 << 10
)

// intakeSessionClaim binds one provisional session identity to exactly one
// host-owned journal and operation. It is stored under the session host root
// before any journal directory/record is created, so caller-selected journal
// paths and operation keys can never create a second card for the session.
// Only digests and identities are stored: not the request text or session key.
type intakeSessionClaim struct {
	Version     int    `json:"version"`
	SessionHash string `json:"session_hash"`
	OperationID string `json:"operation_id"`
	JournalDir  string `json:"journal_dir"`
	RequestHash string `json:"request_hash"`
}

func validateIntakeOperationKey(raw string) error {
	if raw == "" {
		return errors.New("an intake operation key is required")
	}
	if len(raw) > 128 {
		return errors.New("an intake operation key must not exceed 128 characters")
	}
	for index := 0; index < len(raw); index++ {
		char := raw[index]
		alphanumeric := (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9')
		if alphanumeric {
			continue
		}
		if index > 0 && (char == '-' || char == '_' || char == '.') {
			continue
		}
		return fmt.Errorf("intake operation key %q contains unsupported characters", raw)
	}
	return nil
}

func intakeSessionHash(sessionIdentity string) (string, error) {
	trimmed := strings.TrimSpace(sessionIdentity)
	if trimmed == "" {
		return "", errors.New("a provisional session identity is required for an intake ownership claim")
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:]), nil
}

// canonicalIntakeHostRoot resolves the host root once, including symlinked
// ancestors, so lock, claim and journal paths are identical for every caller
// even when the host root does not exist yet.
func canonicalIntakeHostRoot(env Env) (string, error) {
	root, err := hostRoot(env, "")
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return "", errors.New("a session host root is required for intake ownership")
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return "", errors.New("the session host root contains an invalid character")
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("the session host root could not be resolved: %w", err)
	}
	absolute = filepath.Clean(absolute)
	current := absolute
	var suffix []string
	for {
		if resolved, resolveErr := filepath.EvalSymlinks(current); resolveErr == nil {
			resolved = filepath.Clean(resolved)
			for index := len(suffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, suffix[index])
			}
			return filepath.Clean(resolved), nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
	return absolute, nil
}

func ensureIntakeHostRoot(root string) error {
	if strings.TrimSpace(root) == "" {
		return errors.New("a session host root is required")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("the session host root is unavailable: %w", err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("the session host root could not be checked: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("the session host root %s is not a directory", root)
	}
	return nil
}

func ensurePrivateIntakeDirectory(path string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return errors.New("a private intake directory is required")
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return errors.New("the private intake directory contains an invalid character")
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return fmt.Errorf("the private intake directory could not be resolved: %w", err)
	}
	absolute = filepath.Clean(absolute)
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s is not a private directory", absolute)
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(absolute, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func intakeOwnedSessionPaths(hostRoot, sessionHash string) (claimPath, journalDir string, err error) {
	if strings.TrimSpace(hostRoot) == "" || sessionHash == "" {
		return "", "", errors.New("host root and session identity are required for intake ownership")
	}
	if decoded, decodeErr := hex.DecodeString(sessionHash); decodeErr != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != sessionHash {
		return "", "", errors.New("the intake session hash is not canonical")
	}
	claimPath = filepath.Join(hostRoot, "intake-claims", sessionHash+".json")
	journalDir = filepath.Join(hostRoot, "intake-journal", sessionHash)
	for _, candidate := range []string{claimPath, journalDir} {
		relative, relErr := filepath.Rel(hostRoot, candidate)
		if relErr != nil || relative == "." || relative == ".." ||
			strings.HasPrefix(relative, ".."+string(os.PathSeparator)) || filepath.IsAbs(relative) {
			return "", "", errors.New("the intake ownership path escapes the session host root")
		}
	}
	return claimPath, journalDir, nil
}

func intakeClaimRequestHash(boardPath string, expected safeio.Revision, ordinal int, columnTitle, title, request string, intentLabel string) (string, error) {
	if expected == (safeio.Revision{}) {
		return "", errors.New("the reviewed board revision is required for intake ownership")
	}
	payload := struct {
		BoardPath     string `json:"board_path"`
		BoardRevision string `json:"board_revision"`
		ColumnOrdinal int    `json:"column_ordinal"`
		ColumnTitle   string `json:"column_title"`
		Title         string `json:"title"`
		Request       string `json:"request"`
		Intent        string `json:"intent"`
	}{
		BoardPath:     boardPath,
		BoardRevision: expected.String(),
		ColumnOrdinal: ordinal,
		ColumnTitle:   columnTitle,
		Title:         title,
		Request:       request,
		Intent:        intentLabel,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func validIntakeClaimHash(raw string) bool {
	decoded, err := hex.DecodeString(raw)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == raw
}

func validateIntakeSessionClaim(claim intakeSessionClaim) error {
	if claim.Version != intakeSessionClaimVersion {
		return fmt.Errorf("unsupported ownership claim version %d", claim.Version)
	}
	if !validIntakeClaimHash(claim.SessionHash) {
		return errors.New("ownership claim session hash is invalid")
	}
	if err := validateIntakeOperationKey(claim.OperationID); err != nil {
		return fmt.Errorf("ownership claim operation key is invalid: %w", err)
	}
	if strings.TrimSpace(claim.JournalDir) == "" || strings.ContainsRune(claim.JournalDir, '\x00') ||
		!filepath.IsAbs(claim.JournalDir) || filepath.Clean(claim.JournalDir) != claim.JournalDir {
		return errors.New("ownership claim journal path is invalid")
	}
	if !validIntakeClaimHash(claim.RequestHash) {
		return errors.New("ownership claim request digest is invalid")
	}
	return nil
}

func intakeClaimError(format string, args ...any) error {
	return fmt.Errorf("the intake session ownership claim is invalid: "+format, args...)
}

func readIntakeSessionClaim(path string) (intakeSessionClaim, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return intakeSessionClaim{}, false, nil
	}
	if err != nil {
		return intakeSessionClaim{}, false, fmt.Errorf("the intake session ownership claim could not be read: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return intakeSessionClaim{}, false, intakeClaimError("record is not a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return intakeSessionClaim{}, false, intakeClaimError("record permissions are too broad")
	}
	if info.Size() > intakeSessionClaimMaxSize {
		return intakeSessionClaim{}, false, intakeClaimError("record is too large")
	}
	file, err := os.Open(path)
	if err != nil {
		return intakeSessionClaim{}, false, fmt.Errorf("the intake session ownership claim could not be read: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, intakeSessionClaimMaxSize+1))
	if err != nil {
		return intakeSessionClaim{}, false, fmt.Errorf("the intake session ownership claim could not be read: %w", err)
	}
	if len(data) > intakeSessionClaimMaxSize {
		return intakeSessionClaim{}, false, intakeClaimError("record is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var claim intakeSessionClaim
	if err := decoder.Decode(&claim); err != nil {
		return intakeSessionClaim{}, false, intakeClaimError("decode: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return intakeSessionClaim{}, false, intakeClaimError("record has trailing data")
	}
	if err := validateIntakeSessionClaim(claim); err != nil {
		return intakeSessionClaim{}, false, intakeClaimError("%v", err)
	}
	return claim, true, nil
}

func writeIntakeSessionClaim(path string, claim intakeSessionClaim) error {
	if err := validateIntakeSessionClaim(claim); err != nil {
		return intakeClaimError("%v", err)
	}
	directory := filepath.Dir(path)
	if err := ensurePrivateIntakeDirectory(directory); err != nil {
		return fmt.Errorf("the intake claim directory is unavailable: %w", err)
	}
	data, err := json.MarshalIndent(claim, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp, err := os.CreateTemp(directory, ".intake-claim-*.tmp")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	// A hard link publishes the completed record without ever overwriting an
	// existing claim. A crash before this point leaves only an ignored temp
	// file; a crash after it leaves a complete durable claim.
	if err := os.Link(tempName, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return intakeClaimError("record already exists")
		}
		return fmt.Errorf("the intake session ownership claim could not be persisted: %w", err)
	}
	if dir, err := os.Open(directory); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func verifyIntakeSessionClaim(claim intakeSessionClaim, sessionHash, operationID, journalDir, requestHash string, associated bool) error {
	if claim.SessionHash != sessionHash || claim.JournalDir != journalDir {
		return intakeClaimError("session is already bound to journal %s; refusing another journal", claim.JournalDir)
	}
	if claim.OperationID != operationID {
		if associated {
			return intakeClaimError("session is already associated and bound to operation %q; refusing operation %q", claim.OperationID, operationID)
		}
		return intakeClaimError("session is already bound to operation %q; refusing operation %q", claim.OperationID, operationID)
	}
	if claim.RequestHash != requestHash {
		if associated {
			return intakeClaimError("session is already associated and operation %q is bound to a different request", operationID)
		}
		return intakeClaimError("operation %q is bound to a different request", operationID)
	}
	return nil
}
