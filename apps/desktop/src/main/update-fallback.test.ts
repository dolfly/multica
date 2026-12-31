import { describe, expect, it } from "vitest";
import {
  DEFAULT_DOMESTIC_UPDATE_FEED_URL,
  resolveDomesticUpdateFeedUrl,
  shouldFallbackToDomestic,
} from "./update-fallback";

describe("resolveDomesticUpdateFeedUrl", () => {
  it("defaults to the CN mirror when unset", () => {
    expect(resolveDomesticUpdateFeedUrl({})).toBe(DEFAULT_DOMESTIC_UPDATE_FEED_URL);
  });

  it("uses an explicit override and adds a trailing slash", () => {
    expect(
      resolveDomesticUpdateFeedUrl({ VITE_UPDATE_FALLBACK_URL: "https://example.com/download" }),
    ).toBe("https://example.com/download/");
  });

  it("keeps an already-trailing slash", () => {
    expect(
      resolveDomesticUpdateFeedUrl({ VITE_UPDATE_FALLBACK_URL: "https://example.com/download/" }),
    ).toBe("https://example.com/download/");
  });

  it("rejects non-http(s) and malformed values", () => {
    expect(
      resolveDomesticUpdateFeedUrl({ VITE_UPDATE_FALLBACK_URL: "ftp://example.com/download" }),
    ).toBeUndefined();
    expect(
      resolveDomesticUpdateFeedUrl({ VITE_UPDATE_FALLBACK_URL: "not a url" }),
    ).toBeUndefined();
  });
});

describe("shouldFallbackToDomestic", () => {
  it("true for network-classified errors", () => {
    expect(shouldFallbackToDomestic(new Error("ENOTFOUND api.github.com"))).toBe(true);
    expect(shouldFallbackToDomestic(new Error("ERR_CONNECTION_TIMED_OUT"))).toBe(true);
    expect(shouldFallbackToDomestic({ code: "ECONNREFUSED", message: "connect refused" })).toBe(true);
  });

  it("false for non-network errors", () => {
    expect(shouldFallbackToDomestic(new Error("ERR_UPDATER_CHANNEL_FILE_NOT_FOUND"))).toBe(false);
    expect(shouldFallbackToDomestic({ statusCode: 404 })).toBe(false);
    expect(shouldFallbackToDomestic(new Error("unknown thing"))).toBe(false);
  });
});
