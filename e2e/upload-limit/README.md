# Upload limit browser E2E (DO-246)

Independent QA browser checks for the configurable upload limit, written by
TO as cross-validation of the implementation PR. They drive the real web UI
in Chromium via Playwright against a locally running backend + web dev
server.

- `browser_upload_test.py` — attaches a 120 MiB file through the issue
  comment editor, waits for the backend to log the result, asserts the
  upload succeeds (no 413 anywhere in the log), the attachment reference
  renders in the editor, and the bytes download intact from inside the
  browser session.
- `browser_limit_guard_test.py` — with the web app started with a small
  `NEXT_PUBLIC_MAX_UPLOAD_BYTES` (e.g. 10 MiB), attaches an 11 MiB file and
  asserts the UI refuses it with a message naming the configured limit
  ("10 MiB") and that no upload request reaches the backend.

## Setup

1. Backend (`server/`), with a raised limit and local storage:

   ```sh
   PORT=8080 \
   DATABASE_URL=postgres://multica:multica@localhost:5432/multica?sslmode=disable \
   JWT_SECRET=<any-test-secret> \
   MULTICA_MAX_UPLOAD_BYTES=1GiB \
   LOCAL_UPLOAD_DIR=/tmp/e2e-uploads \
   LOCAL_UPLOAD_BASE_URL=http://localhost:8080/uploads \
   MULTICA_PUBLIC_URL=http://localhost:8080 \
   go run ./cmd/server
   ```

2. Web dev server (repo root), with the matching client guard:

   ```sh
   FRONTEND_PORT=3000 NEXT_PUBLIC_MAX_UPLOAD_BYTES=1073741824 pnpm --filter @multica/web dev
   ```

   For the guard test, restart it with a small limit instead:
   `NEXT_PUBLIC_MAX_UPLOAD_BYTES=10485760`.

3. Fixture: a user (with `onboarded_at` set, otherwise the app redirects to
   `/onboarding`), a workspace, an owner membership, one issue, and an
   HS256 JWT for the user signed with the backend's `JWT_SECRET`
   (claims `sub`/`email`/`name`/`exp`/`iat`).

4. Test files: `dd if=/dev/urandom of=big-120m.bin bs=1M count=120` (must
   exceed the old 100 MiB default) and an 11 MiB file for the guard test.

## Run

```sh
python3 -m playwright install chromium  # once

python3 e2e/upload-limit/browser_upload_test.py \
  --token-file /tmp/e2e/token.txt --workspace <slug> --workspace-id <uuid> \
  --issue <identifier> --big-file /tmp/e2e/big-120m.bin \
  --server-log /tmp/e2e/server.log

python3 e2e/upload-limit/browser_limit_guard_test.py \
  --token-file /tmp/e2e/token.txt --workspace <slug> \
  --issue <identifier> --file /tmp/e2e/medium-11m.bin --expect "10 MiB" \
  --server-log /tmp/e2e/server.log
```

## Notes

- The scripts poll the backend log for the upload result instead of
  Playwright network events: with a >100 MiB multipart body the
  `requestfinished` event never reaches the page listener (observed with
  Playwright 1.65 / chromium-1255) even though the backend logs the same
  request completing with 200. The log is also the authoritative evidence
  for the acceptance criterion "no 413 in the logs".
- The app never reaches `networkidle` (realtime connections), so the
  scripts poll for the comment editor's file input instead.
