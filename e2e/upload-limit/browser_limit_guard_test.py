#!/usr/bin/env python3
"""DO-246 browser E2E: the web guard refuses an over-limit file client-side.

Run with the web dev server started with a SMALL configured limit, e.g.
NEXT_PUBLIC_MAX_UPLOAD_BYTES=10485760 (10 MiB), then attach an 11 MiB file:
the UI must refuse with a message naming the configured limit ("10 MiB")
and no /api/upload-file request may reach the backend.

Usage:
  python3 browser_limit_guard_test.py --token-file ... --workspace e2e-upload-lab \
      --issue EEU-1 --file /tmp/e2e-do246/medium-11m.bin --expect "10 MiB" \
      --server-log /tmp/e2e-do246/server.log
"""

import argparse
import json
import re
import sys
import time

from playwright.sync_api import sync_playwright

UPLOAD_RE = re.compile(r"path=/api/upload-file status=(\d+)")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--token-file", required=True)
    parser.add_argument("--workspace", required=True)
    parser.add_argument("--issue", required=True)
    parser.add_argument("--file", required=True)
    parser.add_argument("--expect", required=True, help="limit text the refusal must name, e.g. '10 MiB'")
    parser.add_argument("--server-log", required=True)
    parser.add_argument("--web", default="http://localhost:3000")
    args = parser.parse_args()

    token = open(args.token_file).read().strip()
    failures: list[str] = []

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

        print(f"[1/3] open issue page (web guard configured at {args.expect})")
        page.goto(f"{args.web}/{args.workspace}/issues/{args.issue}",
                  wait_until="domcontentloaded", timeout=120_000)
        file_inputs = page.locator('input[type="file"]')
        waited = 0
        while file_inputs.count() == 0 and waited < 90_000:
            page.wait_for_timeout(2_000)
            waited += 2_000
        if file_inputs.count() == 0:
            print("FAIL: no file input on the issue page")
            return 1

        print("[2/3] attach the over-limit file; expect a client-side refusal")
        file_inputs.last.set_input_files(args.file)

        refusal = None
        deadline = time.time() + 30
        while time.time() < deadline and refusal is None:
            body = page.locator("body").inner_text()
            if args.expect in body:
                refusal = args.expect
                break
            page.wait_for_timeout(1_000)

        if refusal:
            print(f"      refusal text naming {args.expect!r} is visible")
        else:
            page.screenshot(path="/tmp/e2e-do246/missing-refusal.png", full_page=True)
            failures.append(f"no refusal message naming {args.expect!r} appeared within 30s")

        print("[3/3] confirm no upload request reached the backend")
        page.wait_for_timeout(5_000)
        with open(args.server_log, "r", errors="replace") as fh:
            fh.seek(log_offset)
            hits = UPLOAD_RE.findall(fh.read())
        if hits:
            failures.append(f"backend received upload request(s) despite the client guard: {hits}")
        else:
            print("      backend log has no new /api/upload-file lines — request never left the browser")

        context.close()
        browser.close()

    if failures:
        print("\nRESULT: FAIL")
        for f in failures:
            print(f"  - {f}")
        return 1
    print(f"\nRESULT: PASS — over-limit file refused client-side, message names {args.expect}, "
          "zero network traffic")
    return 0


if __name__ == "__main__":
    sys.exit(main())
