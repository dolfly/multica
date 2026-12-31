// @vitest-environment node
import { describe, expect, it } from "vitest";
import {
  DOMESTIC_DOWNLOAD_BASE_URL_ENV,
  domesticAssetUrl,
  domesticDownloadBaseUrl,
  domesticReleaseManifestUrl,
  fetchDomesticRelease,
  rewriteAssetsToDomestic,
} from "./domestic-release";

describe("domesticDownloadBaseUrl", () => {
  it("returns undefined when unset", () => {
    expect(domesticDownloadBaseUrl({})).toBeUndefined();
  });

  it("returns undefined for empty or whitespace", () => {
    expect(domesticDownloadBaseUrl({ [DOMESTIC_DOWNLOAD_BASE_URL_ENV]: "" })).toBeUndefined();
    expect(domesticDownloadBaseUrl({ [DOMESTIC_DOWNLOAD_BASE_URL_ENV]: "   " })).toBeUndefined();
  });

  it("strips trailing slashes", () => {
    expect(
      domesticDownloadBaseUrl({ [DOMESTIC_DOWNLOAD_BASE_URL_ENV]: "https://multica.s3.cofire.cn/download/" }),
    ).toBe("https://multica.s3.cofire.cn/download");
  });

  it("rejects non-http(s) schemes", () => {
    expect(
      domesticDownloadBaseUrl({ [DOMESTIC_DOWNLOAD_BASE_URL_ENV]: "ftp://multica.s3.cofire.cn/download" }),
    ).toBeUndefined();
    expect(
      domesticDownloadBaseUrl({ [DOMESTIC_DOWNLOAD_BASE_URL_ENV]: "not-a-url" }),
    ).toBeUndefined();
  });
});

describe("domesticAssetUrl / domesticReleaseManifestUrl", () => {
  it("joins base and filename", () => {
    expect(domesticAssetUrl("https://multica.s3.cofire.cn/download", "foo.AppImage")).toBe(
      "https://multica.s3.cofire.cn/download/foo.AppImage",
    );
  });

  it("strips a leading slash on the filename", () => {
    expect(domesticAssetUrl("https://multica.s3.cofire.cn/download/", "/foo.AppImage")).toBe(
      "https://multica.s3.cofire.cn/download/foo.AppImage",
    );
  });

  it("points the manifest at latest.json", () => {
    expect(domesticReleaseManifestUrl("https://multica.s3.cofire.cn/download/")).toBe(
      "https://multica.s3.cofire.cn/download/latest.json",
    );
  });
});

describe("rewriteAssetsToDomestic", () => {
  it("rewrites every asset URL to the domestic base", () => {
    const out = rewriteAssetsToDomestic(
      {
        linuxAmd64AppImage: "https://github.com/dolfly/multica/releases/download/v1.0.0/multica-desktop-1.0.0-linux-x86_64.AppImage",
        winX64Exe: "https://github.com/dolfly/multica/releases/download/v1.0.0/multica-desktop-1.0.0-windows-x64.exe",
      },
      "https://multica.s3.cofire.cn/download",
    );
    expect(out.linuxAmd64AppImage).toBe(
      "https://multica.s3.cofire.cn/download/multica-desktop-1.0.0-linux-x86_64.AppImage",
    );
    expect(out.winX64Exe).toBe(
      "https://multica.s3.cofire.cn/download/multica-desktop-1.0.0-windows-x64.exe",
    );
  });

  it("leaves undefined keys untouched", () => {
    const out = rewriteAssetsToDomestic({}, "https://multica.s3.cofire.cn/download");
    expect(out.macArm64Dmg).toBeUndefined();
  });
});

describe("fetchDomesticRelease", () => {
  it("parses a manifest into version + domestic asset URLs", async () => {
    const fetchImpl = (async () =>
      new Response(
        JSON.stringify({
          version: "v1.2.3-fix.1",
          publishedAt: "2026-08-17T10:00:00Z",
          assets: [
            { name: "multica-desktop-1.2.3-fix.1-linux-x86_64.AppImage", size: 100 },
            { name: "multica-desktop-1.2.3-fix.1-windows-x64.exe", size: 200 },
          ],
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      )) as unknown as typeof fetch;

    const release = await fetchDomesticRelease("https://multica.s3.cofire.cn/download", fetchImpl);
    expect(release).not.toBeNull();
    expect(release?.version).toBe("v1.2.3-fix.1");
    expect(release?.publishedAt).toBe("2026-08-17T10:00:00Z");
    expect(release?.assets.linuxAmd64AppImage).toBe(
      "https://multica.s3.cofire.cn/download/multica-desktop-1.2.3-fix.1-linux-x86_64.AppImage",
    );
    expect(release?.assets.winX64Exe).toBe(
      "https://multica.s3.cofire.cn/download/multica-desktop-1.2.3-fix.1-windows-x64.exe",
    );
    expect(release?.sizes.linuxAmd64AppImage).toBe(100);
  });

  it("returns null on non-2xx", async () => {
    const fetchImpl = (async () => new Response("not found", { status: 404 })) as unknown as typeof fetch;
    expect(await fetchDomesticRelease("https://multica.s3.cofire.cn/download", fetchImpl)).toBeNull();
  });

  it("returns null when the manifest has no version", async () => {
    const fetchImpl = (async () =>
      new Response(JSON.stringify({ assets: [] }), {
        status: 200,
        headers: { "content-type": "application/json" },
      })) as unknown as typeof fetch;
    expect(await fetchDomesticRelease("https://multica.s3.cofire.cn/download", fetchImpl)).toBeNull();
  });
});
