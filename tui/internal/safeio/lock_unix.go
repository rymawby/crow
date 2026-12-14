//go:build unix

package safeio

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// LockFile serializes cooperating Crow terminal saves for one target path.
// The lock lives in the system temporary directory keyed by the canonical
// target path, so no sidecar file is created beside the user's notes.
func LockFile(path string) (unlock func(), err error) {
	return lockFile(path, syscall.LOCK_EX)
}

// TryLockFile refuses overlap instead of queueing a second side effect.
func TryLockFile(path string) (unlock func(), err error) {
	return lockFile(path, syscall.LOCK_EX|syscall.LOCK_NB)
}

func lockFile(path string, flags int) (unlock func(), err error) {
	canonical, err := filepath.Abs(path)
	if err != nil {
		canonical = path
	}
	canonical = filepath.Clean(canonical)
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(canonical)); err == nil {
		canonical = filepath.Join(resolved, filepath.Base(canonical))
	}
	dir := filepath.Join(os.TempDir(), "crow-terminal-locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(canonical))
	lockPath := filepath.Join(dir, fmt.Sprintf("%x.lock", sum[:16]))
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), flags)
		if err == syscall.EINTR {
			continue
		}
		break
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
			_ = file.Close()
		})
	}, nil
}
