package handler

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

const (
	// DefaultMaxUploadSize is the per-file upload cap used when
	// MULTICA_MAX_UPLOAD_BYTES is unset, empty, or invalid. Keeping the
	// historical 100 MiB default means existing deployments behave exactly as
	// they did before the limit became configurable.
	DefaultMaxUploadSize int64 = 100 << 20

	// maxUploadBodySlack leaves room for multipart boundaries and metadata
	// inside the whole-request cap.
	maxUploadBodySlack int64 = 1 << 20

	// MaxUploadSizeCeiling bounds the configurable limit. It sits far above any
	// real deployment (the current target is 1 GiB) and exists so a typo in the
	// env var cannot turn into an unbounded read or an overflow.
	MaxUploadSizeCeiling int64 = 4 << 30
)

// ConfiguredMaxUploadSize parses MULTICA_MAX_UPLOAD_BYTES. It accepts a
// positive integer byte count or KB/KiB, MB/MiB, GB/GiB (binary units, matching
// MULTICA_MAX_PREVIEW_SIZE). Empty or invalid values fall back to
// DefaultMaxUploadSize; valid values above MaxUploadSizeCeiling are clamped.
func ConfiguredMaxUploadSize(raw string) int64 {
	size, err := parseUploadSize(raw)
	if err != nil {
		slog.Warn("invalid MULTICA_MAX_UPLOAD_BYTES, using 100 MiB default", "error", err)
		return DefaultMaxUploadSize
	}
	return size
}

func parseUploadSize(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return DefaultMaxUploadSize, nil
	}
	i := 0
	for i < len(value) && value[i] >= '0' && value[i] <= '9' {
		i++
	}
	n, err := strconv.ParseInt(value[:i], 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("upload size must be a positive integer")
	}
	multiplier := int64(1)
	switch strings.ToLower(strings.TrimSpace(value[i:])) {
	case "", "b":
	case "kb", "kib":
		multiplier = 1 << 10
	case "mb", "mib":
		multiplier = 1 << 20
	case "gb", "gib":
		multiplier = 1 << 30
	default:
		return 0, fmt.Errorf("upload size must use bytes, KB/KiB, MB/MiB, or GB/GiB")
	}
	// Clamp before multiplying so even extreme valid values cannot overflow.
	if n > MaxUploadSizeCeiling/multiplier {
		return MaxUploadSizeCeiling, nil
	}
	return n * multiplier, nil
}

// maxUploadSize resolves the effective per-file limit for this handler. Zero
// selects the default, values above the ceiling are clamped.
func (h *Handler) maxUploadSize() int64 {
	size := h.cfg.MaxUploadSizeBytes
	if size <= 0 {
		return DefaultMaxUploadSize
	}
	return min(size, MaxUploadSizeCeiling)
}

// parseUploadForm enforces the same per-file limit in all three places a body
// can be rejected: the whole-request MaxBytesReader, ParseMultipartForm's
// in-memory budget, and the per-part size check.
func (h *Handler) parseUploadForm(w http.ResponseWriter, r *http.Request) error {
	maxUpload := h.maxUploadSize()
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+maxUploadBodySlack)
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		return err
	}
	for _, header := range r.MultipartForm.File["file"] {
		if header.Size > maxUpload {
			return &http.MaxBytesError{Limit: maxUpload}
		}
	}
	// A body cut off exactly at the request cap can reach here as a final part
	// with no bytes and no error: mime/multipart treats an unterminated part as
	// a normal end of file. That is indistinguishable from a deliberately empty
	// upload, so it is left alone rather than rejected with a size check —
	// rejecting size == 0 would break legitimate empty-file uploads.
	return nil
}

// formatUploadLimit renders a byte count for the 413 message so the response
// always states the limit that is actually in force.
func formatUploadLimit(size int64) string {
	switch {
	case size > 0 && size%(1<<30) == 0:
		return fmt.Sprintf("%d GiB", size/(1<<30))
	case size > 0 && size%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", size/(1<<20))
	case size > 0 && size%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", size/(1<<10))
	default:
		return fmt.Sprintf("%d bytes", size)
	}
}
