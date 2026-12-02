package main

// Independent QA tests for DO-246 (configurable per-file upload limit).
//
// These tests exercise the FULL HTTP stack — router -> auth middleware ->
// UploadFile -> parseUploadForm -> storage — against the shared integration
// Postgres, with MULTICA_MAX_UPLOAD_BYTES set per case. They complement the
// handler-level unit tests in internal/handler: here we assert the externally
// visible contract (status code + 413 message text + stored bytes), not just
// the error type returned by parseUploadForm.
//
// Acceptance criteria covered:
//  1. >100 MiB upload succeeds when the limit is raised (criterion: real
//     >100 MiB upload works; browser half is covered by the E2E run).
//  2. Limit+1 byte -> 413 whose message states the ACTUAL configured limit.
//  3. <=100 MiB upload, 2 MiB preview and attachment download unchanged.
//  4. Invalid env values fall back to the 100 MiB default through the whole
//     stack (not just the parser).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/analytics"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/realtime"
)

// uploadZeroReader yields an endless stream of 0xAB bytes without allocating
// the payload in memory client-side. Distinct from all-zero content so the
// stored bytes are easy to recognize.
type uploadZeroReader struct{}

func (uploadZeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0xAB
	}
	return len(p), nil
}

// newUploadLimitServer builds a router exactly the way main.go does, with the
// upload-related env vars pinned per case. Storage is a per-test local dir so
// uploaded objects never leak between cases.
func newUploadLimitServer(t *testing.T, maxUploadEnv string) *httptest.Server {
	t.Helper()
	t.Setenv("S3_BUCKET", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("LOCAL_UPLOAD_DIR", t.TempDir())
	t.Setenv("LOCAL_UPLOAD_BASE_URL", "")
	t.Setenv("MULTICA_MAX_UPLOAD_BYTES", maxUploadEnv)
	// Pin the preview limit to its documented default so case 3 asserts the
	// regression criterion against the same 2 MiB the issue names.
	t.Setenv("MULTICA_MAX_PREVIEW_SIZE", "2MiB")

	hub := realtime.NewHub()
	go hub.Run() // same lifecycle as TestMain: the hub goroutine exits with the test process
	router := NewRouter(testPool, hub, events.New(), analytics.NoopClient{}, nil)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv
}

// streamUpload POSTs a multipart form with one "file" part, streaming the
// body so a >100 MiB case never buffers client-side. content supplies the
// file bytes (an io.LimitReader for synthetic payloads, a strings.Reader for
// real content); extraFields are written as plain form fields ahead of the
// file part.
func streamUpload(t *testing.T, serverURL, filename string, content io.Reader, extraFields map[string]string) *http.Response {
	t.Helper()
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	go func() {
		var err error
		for k, v := range extraFields {
			if err = writer.WriteField(k, v); err != nil {
				break
			}
		}
		var part io.Writer
		if err == nil {
			part, err = writer.CreateFormFile("file", filename)
		}
		if err == nil {
			_, err = io.Copy(part, content)
		}
		if err == nil {
			err = writer.Close()
		}
		pw.CloseWithError(err)
	}()

	req, err := http.NewRequest(http.MethodPost, serverURL+"/api/upload-file", pr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-Workspace-ID", testWorkspaceID)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload request failed: %v", err)
	}
	return resp
}

func readBodyString(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return string(b)
}

// uploadResponse mirrors the subset of the upload payload the tests assert on.
type uploadResponse struct {
	ID        string `json:"id"`
	SizeBytes int64  `json:"size_bytes"`
	Filename  string `json:"filename"`
	URL       string `json:"url"`
}

// Criterion 2 (boundary): with a non-default limit of 150 MiB configured, a
// file of exactly the limit is stored, and limit+1 byte is refused with a 413
// whose message names the configured limit — not the historical 100 MiB and
// not the 1 GiB target.
func TestUploadLimitConfiguredBoundaryFullStack(t *testing.T) {
	const limit int64 = 150 << 20 // 150 MiB: neither the default nor 1 GiB
	srv := newUploadLimitServer(t, "150MiB")

	t.Run("exact limit is accepted", func(t *testing.T) {
		resp := streamUpload(t, srv.URL, "exact.bin", io.LimitReader(uploadZeroReader{}, limit), nil)
		body := readBodyString(t, resp)
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			t.Fatalf("exact-limit upload = %d, want 2xx: %s", resp.StatusCode, body)
		}
		var att uploadResponse
		if err := json.Unmarshal([]byte(body), &att); err != nil {
			t.Fatalf("decode upload response: %v (%s)", err, body)
		}
		if att.SizeBytes != limit {
			t.Fatalf("stored size = %d, want %d", att.SizeBytes, limit)
		}
	})

	t.Run("one byte above limit is 413 with the configured limit in the message", func(t *testing.T) {
		resp := streamUpload(t, srv.URL, "over.bin", io.LimitReader(uploadZeroReader{}, limit+1), nil)
		body := readBodyString(t, resp)
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("over-limit upload = %d, want 413: %s", resp.StatusCode, body)
		}
		if !strings.Contains(body, "150 MiB") {
			t.Fatalf("413 message = %q, want it to state the configured 150 MiB limit", body)
		}
		if strings.Contains(body, "100 MiB") || strings.Contains(body, "1 GiB") {
			t.Fatalf("413 message = %q names a limit that is not in force", body)
		}
	})
}

// Criterion 1 (API half): with the 1 GiB target configured, a file just above
// the historical 100 MiB ceiling uploads successfully end to end.
func TestUploadLimitOneGigAdmitsOver100MiBFullStack(t *testing.T) {
	srv := newUploadLimitServer(t, "1GiB")

	const size = 100<<20 + 1 // one byte above the OLD default
	resp := streamUpload(t, srv.URL, "over-100mib.bin", io.LimitReader(uploadZeroReader{}, size), nil)
	body := readBodyString(t, resp)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("100 MiB + 1 byte upload under a 1 GiB limit = %d, want 2xx: %s", resp.StatusCode, body)
	}
	var att uploadResponse
	if err := json.Unmarshal([]byte(body), &att); err != nil {
		t.Fatalf("decode upload response: %v (%s)", err, body)
	}
	if att.SizeBytes != size {
		t.Fatalf("stored size = %d, want %d", att.SizeBytes, size)
	}
}

// Backward compatibility + criterion 2 at the default: with the env unset
// (empty), the historical 100 MiB cap and its message are unchanged.
func TestUploadLimitDefaultEnvFullStack(t *testing.T) {
	srv := newUploadLimitServer(t, "")

	resp := streamUpload(t, srv.URL, "over-default.bin", io.LimitReader(uploadZeroReader{}, 100<<20+1), nil)
	body := readBodyString(t, resp)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("over-default upload = %d, want 413: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "100 MiB") {
		t.Fatalf("413 message = %q, want the historical 100 MiB wording", body)
	}
}

// Criterion 4 (full stack): an unparseable MULTICA_MAX_UPLOAD_BYTES falls back
// to the 100 MiB default all the way through the running server — the same
// value a deployment with a typo would actually enforce.
func TestUploadLimitInvalidEnvFallsBackFullStack(t *testing.T) {
	for _, raw := range []string{"lots", "10XB", "1.5GB", "-1"} {
		t.Run(fmt.Sprintf("env=%s", raw), func(t *testing.T) {
			srv := newUploadLimitServer(t, raw)
			resp := streamUpload(t, srv.URL, "probe.bin", io.LimitReader(uploadZeroReader{}, 100<<20+1), nil)
			body := readBodyString(t, resp)
			if resp.StatusCode != http.StatusRequestEntityTooLarge {
				t.Fatalf("env %q: over-default upload = %d, want 413: %s", raw, resp.StatusCode, body)
			}
			if !strings.Contains(body, "100 MiB") {
				t.Fatalf("env %q: 413 message = %q, want the 100 MiB default", raw, body)
			}
		})
	}
}

// Criterion 3 (regression): a small upload still works with the new code path,
// and the two neighboring limits the issue calls out are untouched — the 2 MiB
// inline preview and the authenticated attachment download.
func TestUploadLimitSmallFilePreviewDownloadRegression(t *testing.T) {
	srv := newUploadLimitServer(t, "") // default config, historical behavior

	// Bind the upload to an issue so the issue-level attachment listing can
	// see it — members' issue uploads attach immediately.
	issueID := createIssue(t, "Upload limit regression probe")
	t.Cleanup(func() {
		resp := authRequest(t, "DELETE", "/api/issues/"+issueID, nil)
		resp.Body.Close()
	})

	content := strings.Repeat("do-246 regression probe\n", 4096) // ~96 KiB of text
	resp := streamUpload(t, srv.URL, "notes.txt", strings.NewReader(content), map[string]string{"issue_id": issueID})
	body := readBodyString(t, resp)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("small upload = %d, want 2xx: %s", resp.StatusCode, body)
	}
	var att uploadResponse
	if err := json.Unmarshal([]byte(body), &att); err != nil {
		t.Fatalf("decode upload response: %v (%s)", err, body)
	}
	if att.ID == "" {
		t.Fatalf("upload response has no attachment id: %s", body)
	}

	authedGet := func(path string) *http.Response {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("X-Workspace-ID", testWorkspaceID)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		return resp
	}

	t.Run("inline preview under the 2 MiB preview limit still streams", func(t *testing.T) {
		resp := authedGet("/api/attachments/" + att.ID + "/content")
		preview := readBodyString(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("preview = %d, want 200: %s", resp.StatusCode, preview)
		}
		if preview != content {
			t.Fatalf("preview body mismatch: got %d bytes, want %d", len(preview), len(content))
		}
	})

	t.Run("authenticated download returns the stored bytes", func(t *testing.T) {
		resp := authedGet("/api/attachments/" + att.ID + "/download")
		downloaded := readBodyString(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("download = %d, want 200 (proxy mode for local storage): %s", resp.StatusCode, downloaded)
		}
		if downloaded != content {
			t.Fatalf("download body mismatch: got %d bytes, want %d", len(downloaded), len(content))
		}
	})

	t.Run("attachment row is visible in the issue attachment listing", func(t *testing.T) {
		resp := authedGet("/api/issues/" + issueID + "/attachments")
		listing := readBodyString(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("attachment listing = %d, want 200: %s", resp.StatusCode, listing)
		}
		if !strings.Contains(listing, att.ID) {
			t.Fatalf("uploaded attachment %s not in issue listing", att.ID)
		}
	})

	// Keep the DB tidy for the other integration tests sharing this fixture.
	t.Cleanup(func() {
		_, _ = testPool.Exec(context.Background(), `DELETE FROM attachment WHERE id = $1::uuid`, att.ID)
	})
}
