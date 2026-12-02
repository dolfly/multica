import { afterEach, describe, expect, it } from "vitest";

import {
  DEFAULT_MAX_FILE_SIZE,
  MAX_FILE_SIZE_CEILING,
  configureMaxUploadSize,
  formatMaxFileSize,
  parseMaxUploadBytes,
} from "./upload";

// Independent QA edge-case coverage for DO-246 (TO cross-validation pass).
// upload.test.ts covers the happy-path table; this file probes the clamp
// boundary itself, unit-spelling quirks, and two cross-implementation
// asymmetries against the Go parser
// (server/internal/handler/file_upload_limits.go), which serves a DIFFERENT
// variable (MULTICA_MAX_UPLOAD_BYTES vs NEXT_PUBLIC_MAX_UPLOAD_BYTES):
//
//  1. "1 GB" (space between number and unit): the Go parser trims the space
//     and accepts 1 GiB; this parser rejects it and falls back to 100 MiB.
//  2. "99999999999999999999": the Go parser cannot represent it in int64 and
//     falls back to 100 MiB; this parser rounds it into float64 range and
//     clamps to the 4 GiB ceiling.
//
// Both are pinned here as living specification so they cannot silently drift;
// the API stays the authority either way.

describe("parseMaxUploadBytes QA edges", () => {
  it.each([
    ["4GiB", MAX_FILE_SIZE_CEILING], // the ceiling itself must NOT be clamped
    ["4096MiB", MAX_FILE_SIZE_CEILING],
    ["4294967296", MAX_FILE_SIZE_CEILING], // ceiling in plain bytes
    ["4294967297", MAX_FILE_SIZE_CEILING], // one byte above the ceiling clamps
    ["1B", 1], // single byte
    ["1048576B", 1024 ** 2], // byte-suffixed spelling
    ["1024kib", 1024 ** 2], // case-insensitive
  ])("accepts %s as %d", (raw, expected) => {
    expect(parseMaxUploadBytes(raw)).toBe(expected);
  });

  it.each([
    "1 GB", // space between number and unit: rejected here, accepted by the Go parser
    "0B", // zero is invalid in any spelling
    "00",
    "1g", // single-letter unit that is not a real one
    "1GiBB", // doubled suffix
  ])("falls back to the default for %s", (raw) => {
    expect(parseMaxUploadBytes(raw)).toBe(DEFAULT_MAX_FILE_SIZE);
  });

  it("clamps a 20-digit byte count instead of falling back like Go", () => {
    // Go: strconv.ParseInt overflow -> 100 MiB default.
    // JS: Number() rounds into float64 range -> unsafe integer -> ceiling.
    expect(parseMaxUploadBytes("99999999999999999999")).toBe(
      MAX_FILE_SIZE_CEILING,
    );
    expect(parseMaxUploadBytes("99999999999999999999GiB")).toBe(
      MAX_FILE_SIZE_CEILING,
    );
  });
});

describe("configureMaxUploadSize QA edges", () => {
  afterEach(() => {
    configureMaxUploadSize(undefined);
  });

  it("passes the ceiling itself through unclamped", () => {
    expect(configureMaxUploadSize(MAX_FILE_SIZE_CEILING)).toBe(
      MAX_FILE_SIZE_CEILING,
    );
  });

  it("clamps ceiling + 1", () => {
    expect(configureMaxUploadSize(MAX_FILE_SIZE_CEILING + 1)).toBe(
      MAX_FILE_SIZE_CEILING,
    );
  });

  it("falls back to the default for fractional byte counts", () => {
    expect(configureMaxUploadSize(1.5)).toBe(DEFAULT_MAX_FILE_SIZE);
  });
});

describe("formatMaxFileSize QA edges", () => {
  it.each([
    [MAX_FILE_SIZE_CEILING, "4 GiB"], // the clamp ceiling
    [150 * 1024 ** 2, "150 MiB"], // a non-default configured limit
    [1024, "1 KiB"],
    [1025, "1025 bytes"], // non-round values render as bytes
    [0, "0 bytes"],
    [1, "1 bytes"],
  ])("formats %d as %s", (input, expected) => {
    expect(formatMaxFileSize(input)).toBe(expected);
  });
});
