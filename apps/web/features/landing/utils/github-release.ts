import {
  domesticDownloadBaseUrl,
  fetchDomesticRelease,
  rewriteAssetsToDomestic,
} from "./domestic-release";
import {
  ALL_REQUIRED_ASSET_KEYS,
  REQUIRED_ASSET_KEYS_NO_MAC,
  hasCompleteAssetSet,
  hasMacAsset,
  parseReleaseAssets,
  parseReleaseAssetSizes,
  type DownloadAssets,
  type DownloadSizes,
  type GitHubAsset,
} from "./parse-release-assets";

/**
 * Server-side fetcher for the latest downloadable Multica release,
 * designed to run inside a Next.js server component. Response is cached
 * by the Next.js fetch cache for 5 minutes (Vercel ISR) so hitting
 * /download costs at most one GitHub API call per region per 5 minutes.
 *
 * Desktop assets don't all land at the same time: CI uploads Linux and
 * Windows within a minute of each other, but macOS is packaged only when
 * Apple signing/notarization is enabled (APPLE_SIGNING_ENABLED) and lands
 * tens of minutes later. A packaging job can also fail outright and leave a
 * release permanently short of some platforms. Either way the newest
 * release is not always the newest *downloadable* one, so we pull a
 * short window of recent releases and show the newest whose desktop
 * asset set is complete — every button on the page then resolves to a
 * real file.
 *
 * On any failure (network, timeout, rate limit, malformed payload) returns a
 * `null`-shaped result and logs — the page degrades to a "version
 * unavailable" view rather than 500ing.
 */

export interface LatestRelease {
  version: string | null;
  publishedAt: string | null;
  htmlUrl: string | null;
  /** GitHub releases page for the configured repo, always set (even when empty). */
  releasesPageUrl: string;
  assets: DownloadAssets;
  sizes: DownloadSizes;
}

// Repo whose releases back /download. Self-hosted forks override it via
// GITHUB_RELEASES_REPO (e.g. `dolfly/multica`). The default is the fork so
// a self-hosted deploy links and downloads from its own releases rather than
// the upstream managed cloud's assets.
const DEFAULT_RELEASES_REPO = "dolfly/multica";

/** `owner/repo` whose releases the download page reads. */
export function githubReleasesRepo(): string {
  const configured = process.env.GITHUB_RELEASES_REPO?.trim();
  return configured || DEFAULT_RELEASES_REPO;
}

/** The GitHub releases HTML page (used as the "all releases" escape hatch). */
export function githubReleasesPageUrl(): string {
  return `https://github.com/${githubReleasesRepo()}/releases`;
}

function githubReleasesApiUrl(): string {
  return `https://api.github.com/repos/${githubReleasesRepo()}/releases?per_page=5`;
}

const REVALIDATE_SECONDS = 300;

// The homepage hero awaits this on a cold cache, so a GitHub that accepts
// the connection but never answers would hold the whole page. Past this,
// the page renders with the empty release instead.
export const RELEASE_TIMEOUT_MS = 3000;

interface GitHubReleasePayload {
  tag_name?: string;
  published_at?: string;
  html_url?: string;
  prerelease?: boolean;
  draft?: boolean;
  assets?: GitHubAsset[];
}

export async function fetchLatestRelease(): Promise<LatestRelease> {
  const headers: Record<string, string> = {
    Accept: "application/vnd.github+json",
    "X-GitHub-Api-Version": "2022-11-28",
  };
  // Optional PAT for local development and self-hosted deploys where
  // the shared outbound IP keeps hitting the 60-requests/hour
  // unauthenticated limit. Vercel's fetch cache is shared across all
  // regions so production rarely needs this — but the env var lets
  // anyone running the site locally avoid the rate-limit dance. Never
  // prefix this with `NEXT_PUBLIC_`; the token must stay server-side.
  const token = process.env.GITHUB_TOKEN;
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }

  const controller = new AbortController();
  const timer = setTimeout(
    () => controller.abort(new Error(`GitHub API timed out after ${RELEASE_TIMEOUT_MS}ms`)),
    RELEASE_TIMEOUT_MS,
  );
  try {
    const res = await fetch(githubReleasesApiUrl(), {
      next: { revalidate: REVALIDATE_SECONDS },
      headers,
      signal: controller.signal,
    });
    if (!res.ok) {
      throw new Error(`GitHub API responded ${res.status}`);
    }
    const data = (await res.json()) as GitHubReleasePayload[];

    // Skip drafts (never downloadable). Prereleases are KEPT: the fork's
    // release channel is `vX.Y.Z-fix.N`, which GitHub marks prerelease, so
    // filtering them out would leave a self-hosted deploy whose
    // GITHUB_RELEASES_REPO points at the fork with an empty /download.
    const candidates = data.filter((r) => !r.draft);
    const chosen = pickRelease(candidates);
    if (!chosen) {
      // GitHub is reachable but has no usable desktop release. A domestic
      // mirror may still carry one (synced by a later job, or for a repo
      // whose GitHub releases never complete) — prefer it over an empty page.
      return await domesticOrEmptyRelease();
    }

    const domesticBase = domesticDownloadBaseUrl();
    return {
      version: chosen.release.tag_name ?? null,
      publishedAt: chosen.release.published_at ?? null,
      htmlUrl: chosen.release.html_url ?? null,
      releasesPageUrl: githubReleasesPageUrl(),
      assets: domesticBase
        ? rewriteAssetsToDomestic(chosen.assets, domesticBase)
        : chosen.assets,
      sizes: parseReleaseAssetSizes(chosen.release.assets ?? []),
    };
  } catch (err) {
    console.warn("[download] fetchLatestRelease failed:", err);
    // GitHub unreachable (network, rate limit, timeout): fall back to the
    // domestic mirror's manifest when one is configured.
    return await domesticOrEmptyRelease();
  } finally {
    clearTimeout(timer);
  }
}

interface PickedRelease {
  release: GitHubReleasePayload;
  assets: DownloadAssets;
}

/**
 * Newest release whose desktop assets are all present. Falls back to the
 * newest release overall when no candidate is complete — the page then
 * shows what does exist plus its "all releases" escape hatch, which
 * still beats reporting no version at all.
 */
function pickRelease(
  candidates: GitHubReleasePayload[],
): PickedRelease | undefined {
  const parsed = candidates.map((release) => ({
    release,
    assets: parseReleaseAssets(release.assets ?? []),
  }));

  // Mac packaging needs Apple signing/notarization (enabled only when
  // APPLE_SIGNING_ENABLED is set), so the newest release can lag Mac by
  // minutes, and forks without Apple credentials never publish Mac at all.
  // Require Mac only when the candidate window actually contains Mac
  // artifacts — forks then only need the eight Windows/Linux artifacts.
  const requireMac = parsed.some((c) => hasMacAsset(c.assets));
  const required = requireMac ? ALL_REQUIRED_ASSET_KEYS : REQUIRED_ASSET_KEYS_NO_MAC;

  const complete = parsed.find((c) => hasCompleteAssetSet(c.assets, required));
  if (complete) {
    if (complete !== parsed[0]) {
      // Worth a line in the logs: a release that never completes its
      // asset set is invisible on /download until someone notices.
      console.warn(
        `[download] skipping ${parsed[0]?.release.tag_name ?? "latest release"}` +
          ` — incomplete desktop assets; showing ${complete.release.tag_name}`,
      );
    }
    return complete;
  }
  return parsed[0];
}

function emptyRelease(): LatestRelease {
  return {
    version: null,
    publishedAt: null,
    htmlUrl: null,
    releasesPageUrl: githubReleasesPageUrl(),
    assets: {},
    sizes: {},
  };
}

/**
 * Resolve the download release from the domestic mirror when one is
 * configured; otherwise fall back to the empty shape. Used both when GitHub
 * is unreachable and when GitHub has no complete desktop release.
 */
async function domesticOrEmptyRelease(): Promise<LatestRelease> {
  const domesticBase = domesticDownloadBaseUrl();
  if (!domesticBase) return emptyRelease();

  const domestic = await fetchDomesticRelease(domesticBase);
  if (!domestic) return emptyRelease();

  return {
    version: domestic.version,
    publishedAt: domestic.publishedAt,
    htmlUrl: null,
    releasesPageUrl: githubReleasesPageUrl(),
    assets: domestic.assets,
    sizes: domestic.sizes,
  };
}
