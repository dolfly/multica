import { classifyUpdaterError } from "./updater-errors";

/**
 * Desktop self-update domestic fallback. The primary update feed is the
 * GitHub Release (electron-builder's `publish` target). When GitHub is
 * unreachable — the common case for CN deployments behind the GFW — the
 * updater falls back to a generic feed served from the domestic S3 mirror
 * (`multica.s3.cofire.cn/download/*`), which the release workflow's
 * `sync-domestic-downloads` job keeps in step with the GitHub Release.
 */

export const DEFAULT_DOMESTIC_UPDATE_FEED_URL =
  "https://multica.s3.cofire.cn/download/";

/**
 * Resolve the domestic update feed URL. Builds without an explicit
 * `VITE_UPDATE_FALLBACK_URL` keep the fork default mirror; an invalid or
 * non-http(s) value disables the fallback rather than guessing.
 */
export function resolveDomesticUpdateFeedUrl(
  env: { VITE_UPDATE_FALLBACK_URL?: string } = {},
): string | undefined {
  const raw = env.VITE_UPDATE_FALLBACK_URL?.trim();
  if (raw) {
    try {
      const url = new URL(raw);
      if (url.protocol !== "http:" && url.protocol !== "https:") {
        return undefined;
      }
    } catch {
      return undefined;
    }
    return raw.endsWith("/") ? raw : `${raw}/`;
  }
  return DEFAULT_DOMESTIC_UPDATE_FEED_URL;
}

/** Whether an updater error warrants the domestic-mirror fallback. */
export function shouldFallbackToDomestic(error: unknown): boolean {
  return classifyUpdaterError(error) === "network";
}
