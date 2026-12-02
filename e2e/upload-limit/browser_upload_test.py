#!/usr/bin/env python3
"""DO-246 browser E2E: >100 MiB upload through the real web UI.

Prerequisites (see README.md):
  - backend on :8080 with MULTICA_MAX_UPLOAD_BYTES=1GiB and local storage
  - web dev server on :3000 with NEXT_PUBLIC_MAX_UPLOAD_BYTES=1073741824
  - a workspace + issue + bearer token, user with onboarded_at set

Why this polls the server log instead of Playwright network events: with a
>100 MiB multipart body the upload request's requestfinished event never
reaches the page listener (observed with Playwright 1.65 / chromium-1255,
while the backend log shows the same request completing with 200). The
server log is the authoritative evidence for the acceptance criterion
anyway: "no 413 in the logs".

Usage:
  python3 browser_upload_test.py --token-file /tmp/e2e-do246/token.txt \
      --workspace e2e-upload-lab --issue EEU-1 \
      --big-file /tmp/e2e-do246/big-120m.bin --server-log /tmp/e2e-do246/server.log
"""

import argparse
import json
import re
import sys
import time

from playwright.sync_api import sync_playwright

UPLOAD_RE = re.compile(r"path=/api/upload-file status=(\d+)")


def upload_statuses_since(log_path: str, offset: int) -> list[int]:
    with open(log_path, "r", errors="replace") as fh:
        fh.seek(offset)
        return [int(m.group(1)) for m in UPLOAD_RE.finditer(fh.read())]


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--token-file", required=True)
    parser.add_argument("--workspace", required=True)
    parser.add_argument("--issue", required=True)
    parser.add_argument("--big-file", required=True)
    parser.add_argument("--server-log", required=True)
    parser.add_argument("--web", default="http://localhost:3000")
    parser.add_argument("--workspace-id", required=True)
    args = parser.parse_args()

    token = open(args.token_file).read().strip()
    with open(args.big_file, "rb") as fh:
        fh.seek(0, 2)
        big_size = fh.tell()
    assert big_size > 100 * 1024 * 1024, "test file must exceed the old 100 MiB default"
    filename = args.big_file.rsplit("/", 1)[-1]

    failures: list[str] = []
    log_offset = 0
    with open(args.server_log, "r", errors="replace") as fh:
        fh.seek(0, 2)
        log_offset = fh.tell()

    with sync_playwright() as p:
        browser = p.chromium.launch(headless=True)
        context = browser.new_context(viewport={"width": 1400, "height": 900})
        context.add_init_script(
            f"window.localStorage.setItem('multica_token', {json.dumps(token)});"
        )
        page = context.new_page()

        issue_url = f"{args.web}/{args.workspace}/issues/{args.issue}"
        print(f"[1/6] open {issue_url}")
        page.goto(issue_url, wait_until="domcontentloaded", timeout=120_000)

        # The app keeps realtime connections open, so networkidle never
        # fires — poll for the comment editor's file input instead.
        file_inputs = page.locator('input[type="file"]')
        waited = 0
        while file_inputs.count() == 0 and waited < 90_000:
            page.wait_for_timeout(2_000)
            waited += 2_000
        if file_inputs.count() == 0:
            print("FAIL: no file input found on the issue page")
            page.screenshot(path="/tmp/e2e-do246/no-file-input.png", full_page=True)
            return 1
        print(f"      found {file_inputs.count()} file input(s) after {waited // 1000}s")

        print(f"[2/6] attach the {big_size / 1024 / 1024:.0f} MiB file via the editor input")
        t0 = time.time()
        file_inputs.last.set_input_files(args.big_file)

        print("[3/6] wait for the backend to log the upload result")
        deadline = t0 + 420  # dev proxy + local disk are slow; be generous
        statuses: list[int] = []
        while time.time() < deadline:
            statuses = upload_statuses_since(args.server_log, log_offset)
            if statuses:
                break
            time.sleep(3)
        if not statuses:
            print("FAIL: no /api/upload-file log line within 420s")
            page.screenshot(path="/tmp/e2e-do246/upload-timeout.png", full_page=True)
            return 1
        status = statuses[-1]
        elapsed = time.time() - t0
        print(f"      POST /api/upload-file -> status={status} in {elapsed:.1f}s (server log)")

        if status == 413:
            failures.append("upload of a >100 MiB file was 413'd despite the 1 GiB limit")
        elif status != 200:
            failures.append(f"upload returned unexpected status {status}")
        if 413 in statuses:
            failures.append(f"a 413 appeared in the upload log lines: {statuses}")

        print("[4/6] verify the attachment is referenced in the editor UI")
        chip_found = False
        ui_deadline = time.time() + 90
        while time.time() < ui_deadline and not chip_found:
            chip_found = page.get_by_text(filename, exact=False).count() > 0
            if not chip_found:
                page.wait_for_timeout(2_000)
        if not chip_found:
            page.screenshot(path="/tmp/e2e-do246/missing-chip.png", full_page=True)
            failures.append(f"filename {filename!r} not visible in the UI after upload")
        else:
            print(f"      attachment reference {filename!r} is visible")

        print("[5/6] resolve the attachment id and download it from inside the browser")
        # Match the just-uploaded attachment via the issue's attachment
        # listing, fetched from inside the browser session.
        found = page.evaluate(
            """async ([token, wsId, issueRef, filename, bigSize]) => {
                const r = await fetch(`/api/issues/${issueRef}/attachments`,
                    {headers: {Authorization: `Bearer ${token}`, 'X-Workspace-ID': wsId}});
                if (!r.ok) return {error: `list status ${r.status}`};
                const data = await r.json();
                const items = Array.isArray(data) ? data : (data.attachments || []);
                const hit = items.filter(
                    a => a.filename === filename && a.size_bytes === bigSize);
                return hit.length ? {id: hit[hit.length - 1].id} : {error: 'no match', items: items.length};
            }""",
            [token, args.workspace_id, args.issue, filename, big_size],
        )
        if isinstance(found, dict) and found.get("error"):
            print(f"      attachment listing problem: {found}")
        att_id = found.get("id") if isinstance(found, dict) else None
        if att_id:
            dl = page.evaluate(
                """async ([token, wsId, attId]) => {
                    const r = await fetch(`/api/attachments/${attId}/download`,
                        {headers: {Authorization: `Bearer ${token}`, 'X-Workspace-ID': wsId}});
                    const buf = await r.arrayBuffer();
                    return {status: r.status, bytes: buf.byteLength};
                }""",
                [token, args.workspace_id, att_id],
            )
            print(f"      in-browser GET /api/attachments/{att_id}/download -> "
                  f"{dl['status']}, {dl['bytes']} bytes")
            if dl["status"] != 200 or dl["bytes"] != big_size:
                failures.append(
                    f"download mismatch: status={dl['status']} bytes={dl['bytes']}, want 200/{big_size}"
                )
        else:
            failures.append("could not resolve attachment id from the editor DOM")

        print("[6/6] confirm the server log stays free of 413 for this upload")
        final_statuses = upload_statuses_since(args.server_log, log_offset)
        if 413 in final_statuses:
            failures.append(f"413 present in upload log lines: {final_statuses}")
        else:
            print(f"      upload log lines for this run: {final_statuses} — no 413")

        context.close()
        browser.close()

    if failures:
        print("\nRESULT: FAIL")
        for f in failures:
            print(f"  - {f}")
        return 1
    print("\nRESULT: PASS — >100 MiB upload works through the real browser UI, "
          "bytes download intact, and no 413 was logged")
    return 0


if __name__ == "__main__":
    sys.exit(main())
