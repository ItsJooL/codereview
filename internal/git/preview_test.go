package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadBinaryPreviewAllowsBoundedRasterImages(t *testing.T) {
	dir := t.TempDir()
	data := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 16)...)
	if err := os.WriteFile(filepath.Join(dir, "image.png"), data, 0644); err != nil {
		t.Fatal(err)
	}

	preview, err := LoadBinaryPreview(dir, "image.png")
	if err != nil {
		t.Fatalf("LoadBinaryPreview() error = %v", err)
	}
	if preview.MIME != "image/png" || preview.Data == "" || preview.Size != int64(len(data)) {
		t.Fatalf("unexpected preview: %+v", preview)
	}
}

func TestLoadBinaryPreviewRejectsMismatchedAndUnsafeImages(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fake.jpg"), []byte("plain text"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBinaryPreview(dir, "fake.jpg"); err == nil {
		t.Fatal("expected MIME mismatch to be rejected")
	}

	unsafeSVG := `<svg><script>alert(1)</script></svg>`
	if err := os.WriteFile(filepath.Join(dir, "unsafe.svg"), []byte(unsafeSVG), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBinaryPreview(dir, "unsafe.svg"); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("expected unsafe SVG rejection, got %v", err)
	}
}

func TestLoadBinaryPreviewRejectsUnsupportedAndOversizedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), []byte{0, 1, 2}, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBinaryPreview(dir, "data.bin"); err == nil {
		t.Fatal("expected unsupported extension to be rejected")
	}
}
