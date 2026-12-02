package handler

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type uploadZeroReader struct{}

func (uploadZeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestConfiguredMaxUploadSize(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want int64
	}{
		{name: "empty uses default", raw: "", want: DefaultMaxUploadSize},
		{name: "blank uses default", raw: "   ", want: DefaultMaxUploadSize},
		{name: "plain bytes", raw: "1048576", want: 1 << 20},
		{name: "kilobytes", raw: "512KB", want: 512 << 10},
		{name: "kibibytes", raw: "512KiB", want: 512 << 10},
		{name: "megabytes", raw: "500MB", want: 500 << 20},
		{name: "mebibytes", raw: "500MiB", want: 500 << 20},
		{name: "one gibibyte", raw: "1GiB", want: 1 << 30},
		{name: "surrounding spaces", raw: "  250MiB  ", want: 250 << 20},
		{name: "above ceiling clamps", raw: "8GiB", want: MaxUploadSizeCeiling},
		{name: "zero uses default", raw: "0", want: DefaultMaxUploadSize},
		{name: "negative uses default", raw: "-1", want: DefaultMaxUploadSize},
		{name: "garbage uses default", raw: "lots", want: DefaultMaxUploadSize},
		{name: "fraction uses default", raw: "1.5MB", want: DefaultMaxUploadSize},
		{name: "unknown unit uses default", raw: "10XB", want: DefaultMaxUploadSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ConfiguredMaxUploadSize(tc.raw); got != tc.want {
				t.Fatalf("ConfiguredMaxUploadSize(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

func TestMaxUploadSizeResolution(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured int64
		want       int64
	}{
		{name: "zero selects default", configured: 0, want: DefaultMaxUploadSize},
		{name: "negative selects default", configured: -1, want: DefaultMaxUploadSize},
		{name: "configured value wins", configured: 1 << 30, want: 1 << 30},
		{name: "above ceiling clamps", configured: 8 << 30, want: MaxUploadSizeCeiling},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{cfg: Config{MaxUploadSizeBytes: tc.configured}}
			if got := h.maxUploadSize(); got != tc.want {
				t.Fatalf("maxUploadSize() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestFormatUploadLimit(t *testing.T) {
	for _, tc := range []struct {
		size int64
		want string
	}{
		{size: 100 << 20, want: "100 MiB"},
		{size: 1 << 30, want: "1 GiB"},
		{size: 512 << 10, want: "512 KiB"},
		{size: 1536, want: "1536 bytes"},
	} {
		if got := formatUploadLimit(tc.size); got != tc.want {
			t.Fatalf("formatUploadLimit(%d) = %q, want %q", tc.size, got, tc.want)
		}
	}
}

func TestParseUploadFormSizeLimits(t *testing.T) {
	// Deliberately not the default: the whole point is that one configured
	// value drives the request cap, the multipart budget and the part check.
	const configured int64 = 11 << 20
	h := &Handler{cfg: Config{MaxUploadSizeBytes: configured}}

	for _, tc := range []struct {
		name         string
		size         int64
		metadataSize int
		wantLimit    int64
	}{
		{name: "above Next proxy default", size: 11 << 20},
		{name: "below file limit", size: configured - 1},
		{name: "exact file limit with metadata", size: configured, metadataSize: 1024},
		{name: "one byte above file limit", size: configured + 1, wantLimit: configured},
		{name: "request body limit", size: configured, metadataSize: 2 << 20, wantLimit: configured + maxUploadBodySlack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var envelope bytes.Buffer
			writer := multipart.NewWriter(&envelope)
			if _, err := writer.CreateFormFile("file", "attachment.bin"); err != nil {
				t.Fatal(err)
			}
			prefixLen := envelope.Len()
			if err := writer.WriteField("description", strings.Repeat("m", tc.metadataSize)); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			body := io.MultiReader(bytes.NewReader(envelope.Bytes()[:prefixLen]), io.LimitReader(uploadZeroReader{}, tc.size), bytes.NewReader(envelope.Bytes()[prefixLen:]))
			req := httptest.NewRequest(http.MethodPost, "/api/upload-file", body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			err := h.parseUploadForm(httptest.NewRecorder(), req)
			if req.MultipartForm != nil {
				defer req.MultipartForm.RemoveAll()
			}
			if tc.wantLimit != 0 {
				var limitErr *http.MaxBytesError
				if !errors.As(err, &limitErr) || limitErr.Limit != tc.wantLimit {
					t.Fatalf("error = %v, want MaxBytesError with limit %d", err, tc.wantLimit)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			file, header, err := req.FormFile("file")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if header.Size != tc.size {
				t.Fatalf("received %d bytes, want %d", header.Size, tc.size)
			}
			if got := req.FormValue("description"); len(got) != tc.metadataSize {
				t.Fatalf("received %d metadata bytes, want %d", len(got), tc.metadataSize)
			}
		})
	}
}

func TestParseUploadFormDefaultLimit(t *testing.T) {
	// A handler built without the new config field must keep the historical
	// 100 MiB cap, so existing deployments are unaffected by the upgrade.
	h := &Handler{}
	if got := h.maxUploadSize(); got != DefaultMaxUploadSize {
		t.Fatalf("default maxUploadSize() = %d, want %d", got, DefaultMaxUploadSize)
	}

	// The closing boundary has to arrive after the file bytes: a body whose
	// last part is never closed makes mime/multipart treat the truncation as a
	// normal end of file, so the part parses as a 0-byte file instead of
	// tripping the per-part size check.
	var head bytes.Buffer
	writer := multipart.NewWriter(&head)
	if _, err := writer.CreateFormFile("file", "attachment.bin"); err != nil {
		t.Fatal(err)
	}
	prefix := append([]byte(nil), head.Bytes()...)
	suffix := []byte(fmt.Sprintf("\r\n--%s--\r\n", writer.Boundary()))
	body := io.MultiReader(
		bytes.NewReader(prefix),
		io.LimitReader(uploadZeroReader{}, DefaultMaxUploadSize+1),
		bytes.NewReader(suffix),
	)
	req := httptest.NewRequest(http.MethodPost, "/api/upload-file", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	err := h.parseUploadForm(httptest.NewRecorder(), req)
	if req.MultipartForm != nil {
		defer req.MultipartForm.RemoveAll()
	}
	var limitErr *http.MaxBytesError
	if !errors.As(err, &limitErr) || limitErr.Limit != DefaultMaxUploadSize {
		t.Fatalf("error = %v, want MaxBytesError with limit %d", err, DefaultMaxUploadSize)
	}
}

func TestParseUploadFormMalformed(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/api/upload-file", strings.NewReader("broken multipart"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=test")
	err := h.parseUploadForm(httptest.NewRecorder(), req)
	var limitErr *http.MaxBytesError
	if err == nil || errors.As(err, &limitErr) {
		t.Fatalf("expected a malformed multipart error, got %v", err)
	}
}
