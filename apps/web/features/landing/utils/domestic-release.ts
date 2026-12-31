import {
  parseReleaseAssets,
  parseReleaseAssetSizes,
  type DownloadAssets,
  type DownloadSizes,
} from "./parse-release-assets";

/**
 * Domestic download mirror for self-hosted / CN deployments. When
 * `DOMESTIC_DOWNLOAD_BASE_URL` is set, the /download page rewrites desktop
 * asset URLs to this mirror (so CN visitors download from the fast S3
 * bucket instead of GitHub) and falls back to the mirror's `latest.json`
 * manifest when the GitHub Releases API is unreachable.
 *
 * The mirror is a flat S3 prefix (`multica.s3.cofire.cn/download/*`) written
 * by the release workflow's `sync-domestic-downloads` job, which also emits
 * `latest.json`:
 *
 *   {
 *     "version": "v1.2.3-fix.1",
 *     "publishedAt": "2026-01-01T00:00:00Z",
 *     "assets": [{ "name": "multica-desktop-...-linux-x64.AppImage", "size": 123 }]
 *   }
 */

export const DOMESTIC_DOWNLOAD_BASE_URL_ENV = "DOMESTIC_DOWNLOAD_BASE_URL";

export function domesticDownloadBaseUrl(
  env: Record<string, string | undefined> = process.env,
): string | undefined {
  const raw = env[DOMESTIC_DOWNLOAD_BASE_URL_ENV]?.trim();
  if (!raw) return undefined;
  try {
    const url = new URL(raw);
    if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
  } catch {
    return undefined;
  }
  return raw.replace(/\/+$/, "");
}

export function domesticAssetUrl(base: string, filename: string): string {
  return `${base.replace(/\/+$/, "")}/${filename.replace(/^\//, "")}`;
}

export function domesticReleaseManifestUrl(base: string): string {
  return domesticAssetUrl(base, "latest.json");
}

/**
 * Rewrite GitHub `browser_download_url` values to the domestic mirror so the
 * download page links CN visitors to the fast S3 copy of the same asset.
 */
export function rewriteAssetsToDomestic(
  assets: DownloadAssets,
  base: string,
): DownloadAssets {
  const out: DownloadAssets = {};
  for (const [key, url] of Object.entries(assets)) {
    if (typeof url !== "string") continue;
    const filename = url.split("/").pop();
    out[key as keyof DownloadAssets] = filename
      ? domesticAssetUrl(base, filename)
      : url;
  }
  return out;
}

export interface DomesticReleaseManifest {
  version?: string;
  publishedAt?: string;
  assets?: { name: string; size?: number }[];
}

export interface DomesticRelease {
  version: string | null;
  publishedAt: string | null;
  assets: DownloadAssets;
  sizes: DownloadSizes;
}

export const DOMESTIC_RELEASE_TIMEOUT_MS = 3000;

/**
 * Fetch and parse the mirror's `latest.json`. Returns `null` on any failure
 * (network, timeout, malformed payload) so the caller can degrade gracefully.
 */
export async function fetchDomesticRelease(
  base: string,
  fetchImpl: typeof fetch = fetch,
): Promise<DomesticRelease | null> {
  const url = domesticReleaseManifestUrl(base);
  const controller = new AbortController();
  const timer = setTimeout(
    () => controller.abort(new Error(`Domestic manifest timed out after ${DOMESTIC_RELEASE_TIMEOUT_MS}ms`)),
    DOMESTIC_RELEASE_TIMEOUT_MS,
  );
  try {
    const res = await fetchImpl(url, {
      next: { revalidate: 300 },
      signal: controller.signal,
    });
    if (!res.ok) throw new Error(`Domestic manifest responded ${res.status}`);
    const data = (await res.json()) as DomesticReleaseManifest;
    const version = data.version?.trim() || null;
    if (!version) return null;

    const assets = (data.assets ?? []).map((asset) => ({
      name: asset.name,
      browser_download_url: domesticAssetUrl(base, asset.name),
      size: asset.size,
    }));

    return {
      version,
      publishedAt: data.publishedAt ?? null,
      assets: parseReleaseAssets(assets),
      sizes: parseReleaseAssetSizes(assets),
    };
  } catch (err) {
    console.warn("[download] fetchDomesticRelease failed:", err);
    return null;
  } finally {
    clearTimeout(timer);
  }
}
