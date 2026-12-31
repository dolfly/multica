import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const ENV_KEYS = ["DOCS_SITE_ORIGIN", "DOCS_GITHUB_REPO", "DOCS_API_ORIGIN"] as const;

beforeEach(() => {
  vi.resetModules();
  for (const key of ENV_KEYS) delete process.env[key];
});

afterEach(() => {
  for (const key of ENV_KEYS) delete process.env[key];
});

describe("brand-urls defaults", () => {
  it("defaults the GitHub repo to the fork", async () => {
    const mod = await import("./brand-urls");
    expect(mod.GITHUB_REPO).toBe("dolfly/multica");
    expect(mod.GITHUB_ORIGIN).toBe("https://github.com/dolfly/multica");
    expect(mod.RAW_GITHUB_ORIGIN).toBe("https://raw.githubusercontent.com/dolfly/multica");
  });

  it("defaults the site origin to the brand", async () => {
    const mod = await import("./brand-urls");
    expect(mod.SITE_ORIGIN).toBe("https://www.multica.ai");
  });

  it("defaults the API origin to the cloud when not self-hosted", async () => {
    const mod = await import("./brand-urls");
    expect(mod.API_ORIGIN).toBe("https://api.multica.ai");
  });

  it("derives the API origin from the site origin when self-hosted", async () => {
    process.env.DOCS_SITE_ORIGIN = "https://multica.cofire.cn";
    const mod = await import("./brand-urls");
    expect(mod.API_ORIGIN).toBe("https://multica.cofire.cn");
  });

  it("honors an explicit DOCS_API_ORIGIN override", async () => {
    process.env.DOCS_SITE_ORIGIN = "https://multica.cofire.cn";
    process.env.DOCS_API_ORIGIN = "https://api.multica.cofire.cn";
    const mod = await import("./brand-urls");
    expect(mod.API_ORIGIN).toBe("https://api.multica.cofire.cn");
  });

  it("falls back to the default repo for malformed DOCS_GITHUB_REPO", async () => {
    process.env.DOCS_GITHUB_REPO = "not-a-valid-repo-value";
    const mod = await import("./brand-urls");
    expect(mod.GITHUB_REPO).toBe("dolfly/multica");
  });
});

describe("rewriteBrandUrls", () => {
  it("rewrites bare and www multica.ai to the site origin", async () => {
    process.env.DOCS_SITE_ORIGIN = "https://multica.cofire.cn";
    const { rewriteBrandUrls } = await import("./brand-urls");

    expect(rewriteBrandUrls("https://multica.ai/download")).toBe(
      "https://multica.cofire.cn/download",
    );
    expect(rewriteBrandUrls("https://www.multica.ai/pricing")).toBe(
      "https://multica.cofire.cn/pricing",
    );
    expect(rewriteBrandUrls("visit https://multica.ai today")).toBe(
      "visit https://multica.cofire.cn today",
    );
  });

  it("rewrites the main repo but leaves sibling repos alone", async () => {
    const { rewriteBrandUrls } = await import("./brand-urls");

    expect(rewriteBrandUrls("https://github.com/multica-ai/multica")).toBe(
      "https://github.com/dolfly/multica",
    );
    expect(rewriteBrandUrls("https://github.com/multica-ai/multica/issues")).toBe(
      "https://github.com/dolfly/multica/issues",
    );
    expect(rewriteBrandUrls("https://github.com/multica-ai/multica.git")).toBe(
      "https://github.com/dolfly/multica.git",
    );
    // Sibling repos are not forked and must stay upstream.
    expect(rewriteBrandUrls("https://github.com/multica-ai/multica-themes")).toBe(
      "https://github.com/multica-ai/multica-themes",
    );
    expect(rewriteBrandUrls("https://github.com/multica-ai/multica-cli")).toBe(
      "https://github.com/multica-ai/multica-cli",
    );
  });

  it("rewrites the raw install script origin and its branch to dev", async () => {
    const { rewriteBrandUrls } = await import("./brand-urls");

    expect(
      rewriteBrandUrls(
        "curl -fsSL https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.sh | bash",
      ),
    ).toBe(
      "curl -fsSL https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.sh | bash",
    );
    expect(
      rewriteBrandUrls(
        "irm https://raw.githubusercontent.com/multica-ai/multica/main/scripts/install.ps1 | iex",
      ),
    ).toBe(
      "irm https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.ps1 | iex",
    );
  });

  it("leaves blob/main source-file links on main", async () => {
    const { rewriteBrandUrls } = await import("./brand-urls");

    expect(
      rewriteBrandUrls(
        "https://github.com/multica-ai/multica/blob/main/apps/docs/lib/brand-urls.ts",
      ),
    ).toBe(
      "https://github.com/dolfly/multica/blob/main/apps/docs/lib/brand-urls.ts",
    );
  });

  it("rewrites api.multica.ai to the configured API origin", async () => {
    process.env.DOCS_SITE_ORIGIN = "https://multica.cofire.cn";
    const { rewriteBrandUrls } = await import("./brand-urls");

    expect(rewriteBrandUrls("https://api.multica.ai/w/foo/mcp")).toBe(
      "https://multica.cofire.cn/w/foo/mcp",
    );
  });

  it("leaves unrelated hosts untouched", async () => {
    const { rewriteBrandUrls } = await import("./brand-urls");

    expect(rewriteBrandUrls("https://telemetry.multica.ai/v1/telemetry/events")).toBe(
      "https://telemetry.multica.ai/v1/telemetry/events",
    );
    expect(rewriteBrandUrls("https://example.com/multica.ai")).toBe(
      "https://example.com/multica.ai",
    );
  });
});
