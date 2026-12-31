// @vitest-environment node
import { describe, expect, it } from "vitest";
import {
  BRAND_APP_ORIGIN,
  localizedDocsUrl,
  resolveHelpLinks,
} from "./help-links";

function expectedLinks(origin: string) {
  return {
    docsUrl: `${origin}/docs`,
    changelogUrl: `${origin}/changelog`,
    pricingUrl: `${origin}/pricing`,
    downloadUrl: `${origin}/download`,
    termsUrl: `${origin}/terms`,
    privacyUrl: `${origin}/privacy`,
  };
}

describe("resolveHelpLinks", () => {
  it("falls back to the brand origin when no app URL is configured", () => {
    expect(resolveHelpLinks(undefined)).toEqual(expectedLinks("https://multica.ai"));
    expect(resolveHelpLinks("")).toEqual(resolveHelpLinks(undefined));
  });

  it("derives links from the deployment app URL", () => {
    expect(resolveHelpLinks("https://multica.cofire.cn")).toEqual(
      expectedLinks("https://multica.cofire.cn"),
    );
  });

  it("strips trailing slashes from the app URL", () => {
    expect(resolveHelpLinks("https://multica.cofire.cn///")).toEqual(
      expectedLinks("https://multica.cofire.cn"),
    );
  });

  it("accepts a scheme-less host and assumes https", () => {
    expect(resolveHelpLinks("multica.cofire.cn")).toEqual(
      expectedLinks("https://multica.cofire.cn"),
    );
  });

  it("ignores path, query and fragment components", () => {
    expect(resolveHelpLinks("https://multica.cofire.cn/console?x=1#y")).toEqual(
      expectedLinks("https://multica.cofire.cn"),
    );
  });

  it("rejects non-http(s) schemes and falls back to the brand", () => {
    expect(resolveHelpLinks("file:///tmp/app")).toEqual(expectedLinks("https://multica.ai"));
  });
});

describe("localizedDocsUrl", () => {
  const docsUrl = "https://multica.cofire.cn/docs";

  it("keeps English prefix-less", () => {
    expect(localizedDocsUrl(docsUrl, "en", "/daemon-runtimes")).toBe(
      "https://multica.cofire.cn/docs/daemon-runtimes",
    );
  });

  it("applies the language prefix", () => {
    expect(localizedDocsUrl(docsUrl, "zh-Hans", "/daemon-runtimes")).toBe(
      "https://multica.cofire.cn/docs/zh/daemon-runtimes",
    );
    expect(localizedDocsUrl(docsUrl, "zh-Hant", "/daemon-runtimes")).toBe(
      "https://multica.cofire.cn/docs/zh-Hant/daemon-runtimes",
    );
  });

  it("supports a bare root path", () => {
    expect(localizedDocsUrl(docsUrl, "zh-Hans", "")).toBe(
      "https://multica.cofire.cn/docs/zh",
    );
  });
});

describe("BRAND_APP_ORIGIN", () => {
  it("points at the managed cloud", () => {
    expect(BRAND_APP_ORIGIN).toBe("https://multica.ai");
  });
});
