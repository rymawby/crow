package capture

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Import copies validated staged files into the durable store. A batch is
// all-or-nothing so a partial failure cannot look successful.
func (i Importer) Import(files []StagedAttachment, batchID string) ([]Attachment, error) {
	if len(files) == 0 {
		return nil, nil
	}
	root := i.Root
	if strings.TrimSpace(root) == "" {
		return nil, &AttachmentError{Message: "Crow's attachment store is not configured."}
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, &AttachmentError{Message: "Crow's attachment store could not be prepared: " + err.Error()}
	}
	root = filepath.Clean(absolute)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, &AttachmentError{Message: "Crow's attachment store could not be prepared: " + err.Error()}
	}
	batch := safeComponent(batchID)
	if batch == "" {
		batch = NewID()
	}
	batchPath := filepath.Join(root, batch)
	if !contained(batchPath, root) {
		return nil, &AttachmentError{Message: "The attachment batch name is invalid."}
	}
	if err := os.Mkdir(batchPath, 0o700); err != nil {
		return nil, &AttachmentError{Message: "The attachment store could not be prepared: " + err.Error()}
	}
	var imported []Attachment
	for index, file := range files {
		destination := uniqueDestination(batchPath, file.Name, index+1)
		if err := copyFile(file.Path, destination); err != nil {
			_ = os.RemoveAll(batchPath)
			return nil, err
		}
		info, err := os.Stat(destination)
		if err != nil {
			_ = os.RemoveAll(batchPath)
			return nil, &AttachmentError{Message: fmt.Sprintf("%q could not be verified after copying.", file.Name)}
		}
		digest, err := fileDigest(destination)
		if err != nil || info.Size() != file.ByteCount || digest != file.Digest {
			_ = os.RemoveAll(batchPath)
			return nil, &AttachmentError{Message: fmt.Sprintf("%q could not be verified after copying.", file.Name)}
		}
		imported = append(imported, Attachment{
			ID: NewID(), Name: file.Name, Path: destination, ByteCount: info.Size(), IsImage: file.IsImage,
		})
	}
	return imported, nil
}

// RemoveBatch removes one imported batch after a rolled-back capture.
func (i Importer) RemoveBatch(batchID string) {
	if strings.TrimSpace(i.Root) == "" {
		return
	}
	batch := safeComponent(batchID)
	if batch == "" {
		return
	}
	root, err := filepath.Abs(i.Root)
	if err != nil {
		return
	}
	path := filepath.Join(root, batch)
	if contained(path, root) {
		_ = os.RemoveAll(path)
	}
}

// AttachmentError is an actionable attachment failure.
type AttachmentError struct{ Message string }

func (e *AttachmentError) Error() string { return e.Message }

func copyFile(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return &AttachmentError{Message: "The captured file could not be copied: " + err.Error()}
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return &AttachmentError{Message: "The captured file could not be copied into Crow: " + err.Error()}
	}
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return &AttachmentError{Message: "The captured file could not be copied into Crow: " + err.Error()}
	}
	if err := output.Sync(); err != nil {
		output.Close()
		return &AttachmentError{Message: "The captured file could not be copied into Crow: " + err.Error()}
	}
	return output.Close()
}

func uniqueDestination(directory, name string, index int) string {
	safe := safeFileName(name)
	candidate := filepath.Join(directory, safe)
	suffix := 2
	for {
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
		candidate = filepath.Join(directory, fmt.Sprintf("%d-%d-%s", index, suffix, safe))
		suffix++
	}
}

func safeFileName(name string) string {
	base := filepath.Base(name)
	value := strings.NewReplacer(":", "-", "/", "-", "\\", "-").Replace(base)
	value = strings.Trim(value, ". ")
	if value == "" {
		value = "Attachment"
	}
	if len([]rune(value)) > 120 {
		value = string([]rune(value)[:120])
	}
	return value
}

func safeComponent(value string) string {
	var builder strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// NewID returns a lowercase RFC 4122 version 4 identifier.
func NewID() string {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return fmt.Sprintf("%d", os.Getpid())
	}
	data[6] = (data[6] & 0x0f) | 0x40
	data[8] = (data[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(data)
	return encoded[0:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:32]
}
