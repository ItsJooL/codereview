package git

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// MaxPreviewBytes bounds binary data returned to the browser.
const MaxPreviewBytes = 2 << 20

// BinaryPreview is a safe, bounded browser preview payload.
type BinaryPreview struct {
	Path string `json:"path"`
	MIME string `json:"mime"`
	Data string `json:"data"`
	Size int64  `json:"size"`
}

// LoadBinaryPreview loads only explicitly supported image types. SVG is
// returned as data for client-side DOMPurify sanitization after rejecting
// obvious executable content server-side.
func LoadBinaryPreview(root, filePath string) (*BinaryPreview, error) {
	clean := filepath.Clean(filepath.FromSlash(filePath))
	if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
		return nil, fmt.Errorf("invalid preview path")
	}
	ext := strings.ToLower(filepath.Ext(clean))
	mimeType, supported := map[string]string{
		".png":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".gif":  "image/gif",
		".webp": "image/webp",
		".svg":  "image/svg+xml",
		".ico":  "image/x-icon",
		".bmp":  "image/bmp",
		".avif": "image/avif",
	}[ext]
	if !supported {
		return nil, fmt.Errorf("unsupported preview format")
	}

	fullPath := filepath.Join(root, clean)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve preview root: %w", err)
	}
	resolvedPath, err := filepath.EvalSymlinks(fullPath)
	if err != nil {
		return nil, fmt.Errorf("resolve preview path: %w", err)
	}
	relative, err := filepath.Rel(resolvedRoot, resolvedPath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("preview path escapes repository")
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return nil, fmt.Errorf("stat preview: %w", err)
	}
	if info.IsDir() || info.Size() > MaxPreviewBytes {
		return nil, fmt.Errorf("preview exceeds %d byte limit", MaxPreviewBytes)
	}
	file, err := os.Open(fullPath)
	if err != nil {
		return nil, fmt.Errorf("open preview: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxPreviewBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read preview: %w", err)
	}
	if len(data) > MaxPreviewBytes {
		return nil, fmt.Errorf("preview exceeds %d byte limit", MaxPreviewBytes)
	}

	if ext == ".svg" {
		lower := strings.ToLower(string(data))
		for _, marker := range []string{"<script", "<!doctype", "javascript:", " onload=", " onclick=", " onerror="} {
			if strings.Contains(lower, marker) {
				return nil, fmt.Errorf("unsafe SVG content")
			}
		}
		if !strings.Contains(lower, "<svg") {
			return nil, fmt.Errorf("invalid SVG content")
		}
	} else {
		detected := http.DetectContentType(data)
		if ext == ".webp" {
			if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
				return nil, fmt.Errorf("MIME does not match .webp")
			}
		} else if ext == ".ico" || ext == ".bmp" || ext == ".avif" {

		} else if detected != mimeType {
			return nil, fmt.Errorf("MIME does not match %s", ext)
		}
	}

	return &BinaryPreview{
		Path: filePath,
		MIME: mimeType,
		Data: base64.StdEncoding.EncodeToString(data),
		Size: info.Size(),
	}, nil
}
