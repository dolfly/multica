import { afterEach, describe, expect, it } from "vitest";
import {
  DEFAULT_MAX_FILE_SIZE,
  MAX_FILE_SIZE_CEILING,
  configureMaxUploadSize,
  formatMaxFileSize,
  maxFileSize,
  parseMaxUploadBytes,
} from "./upload";

describe("parseMaxUploadBytes", () => {
  it("defaults to 100 MiB when the build arg is unset", () => {
    for (const raw of [undefined, null, "", "   "]) {
      expect(parseMaxUploadBytes(raw), `raw=${JSON.stringify(raw)}`).toBe(
        DEFAULT_MAX_FILE_SIZE,
      );
    }
  });

  it("defaults to 100 MiB for invalid values", () => {
    for (const raw of ["lots", "1.5MB", "-1", "0", "10XB", "1 2 3"]) {
      expect(parseMaxUploadBytes(raw), `raw=${raw}`).toBe(DEFAULT_MAX_FILE_SIZE);
    }
  });

  it("accepts bytes and binary units", () => {
    const cases: Array<[string, number]> = [
      ["1073741824", 1024 * 1024 * 1024],
      ["500MB", 500 * 1024 * 1024],
      ["500MiB", 500 * 1024 * 1024],
      ["512KiB", 512 * 1024],
      ["2GB", 2 * 1024 * 1024 * 1024],
      ["  250MiB  ", 250 * 1024 * 1024],
    ];
    for (const [raw, want] of cases) {
      expect(parseMaxUploadBytes(raw), `raw=${raw}`).toBe(want);
    }
  });

  it("clamps values above 4 GiB", () => {
    expect(parseMaxUploadBytes("8GiB")).toBe(MAX_FILE_SIZE_CEILING);
  });
});

describe("configureMaxUploadSize / maxFileSize", () => {
  afterEach(() => {
    configureMaxUploadSize(undefined);
  });

  it("defaults to 100 MiB until the app shell configures a value", () => {
    expect(maxFileSize()).toBe(DEFAULT_MAX_FILE_SIZE);
  });

  it("applies the configured value", () => {
    expect(configureMaxUploadSize(1024 * 1024 * 1024)).toBe(1024 * 1024 * 1024);
    expect(maxFileSize()).toBe(1024 * 1024 * 1024);
  });

  it("falls back to the default for zero or invalid numbers", () => {
    for (const size of [0, -1, Number.NaN, Number.POSITIVE_INFINITY]) {
      expect(configureMaxUploadSize(size), `size=${size}`).toBe(
        DEFAULT_MAX_FILE_SIZE,
      );
    }
  });

  it("clamps values above the ceiling", () => {
    expect(configureMaxUploadSize(MAX_FILE_SIZE_CEILING * 2)).toBe(
      MAX_FILE_SIZE_CEILING,
    );
  });
});

describe("formatMaxFileSize", () => {
  it("renders binary units and falls back to bytes", () => {
    expect(formatMaxFileSize(100 * 1024 * 1024)).toBe("100 MiB");
    expect(formatMaxFileSize(1024 * 1024 * 1024)).toBe("1 GiB");
    expect(formatMaxFileSize(512 * 1024)).toBe("512 KiB");
    expect(formatMaxFileSize(1536)).toBe("1536 bytes");
  });

  it("uses the configured limit by default", () => {
    configureMaxUploadSize(1024 * 1024 * 1024);
    expect(formatMaxFileSize()).toBe("1 GiB");
  });
});