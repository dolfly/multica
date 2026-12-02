/**
 * Per-file upload cap, shared by every upload entry point in the web app.
 *
 * `packages/core` never reads `process.env`: the app shell resolves the
 * build-time value and hands it to `configureMaxUploadSize` through
 * `CoreProvider`. The accepted syntax is a positive integer byte count or
 * `KB`/`KiB`, `MB`/`MiB`, `GB`/`GiB` (binary units), matching the API's
 * `MULTICA_MAX_UPLOAD_BYTES`. Unset, empty, or invalid values fall back to
 * 100 MiB, and valid values above 4 GiB are clamped.
 *
 * Keep this in sync with the API: the browser guard only decides whether a
 * request is sent, the API stays the authority.
 */
export const DEFAULT_MAX_FILE_SIZE = 100 * 1024 * 1024;
export const MAX_FILE_SIZE_CEILING = 4 * 1024 * 1024 * 1024;

function normalizeMaxUploadSize(size: number): number {
  if (!Number.isSafeInteger(size) || size <= 0) return DEFAULT_MAX_FILE_SIZE;
  return Math.min(size, MAX_FILE_SIZE_CEILING);
}

/** Parses the build-time `NEXT_PUBLIC_MAX_UPLOAD_BYTES` syntax. */
export function parseMaxUploadBytes(raw: string | undefined | null): number {
  const value = raw?.trim();
  if (!value) return DEFAULT_MAX_FILE_SIZE;
  const match = /^(\d+)([a-zA-Z]*)$/.exec(value);
  if (!match) return DEFAULT_MAX_FILE_SIZE;
  const amount = Number(match[1] ?? "");
  const unit = (match[2] ?? "").toLowerCase();
  const multiplier =
    unit === "" || unit === "b"
      ? 1
      : unit === "kb" || unit === "kib"
        ? 1024
        : unit === "mb" || unit === "mib"
          ? 1024 * 1024
          : unit === "gb" || unit === "gib"
            ? 1024 * 1024 * 1024
            : 0;
  if (multiplier === 0 || amount <= 0) return DEFAULT_MAX_FILE_SIZE;
  const size = amount * multiplier;
  if (!Number.isSafeInteger(size)) return MAX_FILE_SIZE_CEILING;
  return normalizeMaxUploadSize(size);
}

let configuredMaxFileSize = DEFAULT_MAX_FILE_SIZE;

/**
 * Called once at app boot by `CoreProvider`. Passing `undefined` restores the
 * 100 MiB default. Returns the value that is now in force.
 */
export function configureMaxUploadSize(
  size: number | undefined | null,
): number {
  configuredMaxFileSize = normalizeMaxUploadSize(size ?? 0);
  return configuredMaxFileSize;
}

/** The per-file cap currently in force. */
export function maxFileSize(): number {
  return configuredMaxFileSize;
}

/** Renders a byte count for user-facing "exceeds the limit" messages. */
export function formatMaxFileSize(size: number = configuredMaxFileSize): string {
  if (size > 0 && size % (1024 * 1024 * 1024) === 0) {
    return `${size / (1024 * 1024 * 1024)} GiB`;
  }
  if (size > 0 && size % (1024 * 1024) === 0) {
    return `${size / (1024 * 1024)} MiB`;
  }
  if (size > 0 && size % 1024 === 0) {
    return `${size / 1024} KiB`;
  }
  return `${size} bytes`;
}