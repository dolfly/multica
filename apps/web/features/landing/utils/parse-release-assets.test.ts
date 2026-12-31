// @vitest-environment node
import { describe, expect, it } from "vitest";
import {
  REQUIRED_ASSET_KEYS_NO_MAC,
  hasCompleteAssetSet,
  hasMacAsset,
  parseReleaseAssetSizes,
  parseReleaseAssets,
} from "./parse-release-assets";

function asset(name: string) {
  return {
    name,
    browser_download_url: `https://github.test/releases/${name}`,
  };
}

describe("parseReleaseAssets", () => {
  it("keeps both Apple Silicon and Intel macOS installers", () => {
    const assets = parseReleaseAssets([
      asset("multica-desktop-0.4.2-mac-arm64.dmg"),
      asset("multica-desktop-0.4.2-mac-arm64.zip"),
      asset("multica-desktop-0.4.2-mac-x64.dmg"),
      asset("multica-desktop-0.4.2-mac-x64.zip"),
      asset("multica-desktop-0.4.2-mac-x64.dmg.blockmap"),
      asset("latest-x64-mac.yml"),
    ]);

    expect(assets).toEqual({
      macArm64Dmg:
        "https://github.test/releases/multica-desktop-0.4.2-mac-arm64.dmg",
      macArm64Zip:
        "https://github.test/releases/multica-desktop-0.4.2-mac-arm64.zip",
      macX64Dmg:
        "https://github.test/releases/multica-desktop-0.4.2-mac-x64.dmg",
      macX64Zip:
        "https://github.test/releases/multica-desktop-0.4.2-mac-x64.zip",
    });
  });

  it("parses fork -fix.N artifacts (hyphenated version, no Mac)", () => {
    const assets = parseReleaseAssets(FORK_ARTIFACT_NAMES.map(asset));

    expect(assets).toEqual({
      linuxAmd64AppImage:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-linux-x86_64.AppImage",
      linuxAmd64Deb:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-linux-amd64.deb",
      linuxAmd64Rpm:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-linux-x86_64.rpm",
      linuxArm64AppImage:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-linux-arm64.AppImage",
      linuxArm64Deb:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-linux-arm64.deb",
      linuxArm64Rpm:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-linux-aarch64.rpm",
      winX64Exe:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-windows-x64.exe",
      winArm64Exe:
        "https://github.test/releases/multica-desktop-0.19.1-fix.1-windows-arm64.exe",
    });
  });
});

/** The eight Windows/Linux desktop artifacts a fork `-fix.N` release carries. */
const FORK_ARTIFACT_NAMES = [
  "multica-desktop-0.19.1-fix.1-linux-x86_64.AppImage",
  "multica-desktop-0.19.1-fix.1-linux-amd64.deb",
  "multica-desktop-0.19.1-fix.1-linux-x86_64.rpm",
  "multica-desktop-0.19.1-fix.1-linux-arm64.AppImage",
  "multica-desktop-0.19.1-fix.1-linux-arm64.deb",
  "multica-desktop-0.19.1-fix.1-linux-aarch64.rpm",
  "multica-desktop-0.19.1-fix.1-windows-x64.exe",
  "multica-desktop-0.19.1-fix.1-windows-arm64.exe",
];

/** Every artifact name a finished release publishes, in real-world form —
 *  note Linux arch varies by format (x86_64 for AppImage/rpm, amd64 for
 *  deb; aarch64 for rpm, arm64 for the rest). */
const ALL_ARTIFACT_NAMES = [
  "multica-desktop-0.4.27-mac-arm64.dmg",
  "multica-desktop-0.4.27-mac-arm64.zip",
  "multica-desktop-0.4.27-mac-x64.dmg",
  "multica-desktop-0.4.27-mac-x64.zip",
  "multica-desktop-0.4.27-windows-x64.exe",
  "multica-desktop-0.4.27-windows-arm64.exe",
  "multica-desktop-0.4.27-linux-x86_64.AppImage",
  "multica-desktop-0.4.27-linux-amd64.deb",
  "multica-desktop-0.4.27-linux-x86_64.rpm",
  "multica-desktop-0.4.27-linux-arm64.AppImage",
  "multica-desktop-0.4.27-linux-arm64.deb",
  "multica-desktop-0.4.27-linux-aarch64.rpm",
];

describe("hasCompleteAssetSet", () => {
  it("accepts a release carrying all twelve desktop artifacts", () => {
    const assets = parseReleaseAssets(ALL_ARTIFACT_NAMES.map(asset));
    expect(hasCompleteAssetSet(assets)).toBe(true);
  });

  it("rejects a release missing any single artifact", () => {
    for (const dropped of ALL_ARTIFACT_NAMES) {
      const assets = parseReleaseAssets(
        ALL_ARTIFACT_NAMES.filter((n) => n !== dropped).map(asset),
      );
      expect(hasCompleteAssetSet(assets), `missing ${dropped}`).toBe(false);
    }
  });

  it("rejects an empty asset set", () => {
    expect(hasCompleteAssetSet({})).toBe(false);
  });

  it("treats a fork release as complete under the no-Mac rule", () => {
    const assets = parseReleaseAssets(FORK_ARTIFACT_NAMES.map(asset));
    expect(hasCompleteAssetSet(assets, REQUIRED_ASSET_KEYS_NO_MAC)).toBe(true);
    expect(hasCompleteAssetSet(assets)).toBe(false);
  });
});

describe("hasMacAsset", () => {
  it("detects Mac artifacts", () => {
    expect(hasMacAsset(parseReleaseAssets([asset("multica-desktop-0.4.2-mac-arm64.dmg")]))).toBe(true);
    expect(hasMacAsset(parseReleaseAssets(FORK_ARTIFACT_NAMES.map(asset)))).toBe(false);
    expect(hasMacAsset({})).toBe(false);
  });
});

describe("parseReleaseAssetSizes", () => {
  it("keys sizes like the asset map and skips auxiliary files", () => {
    const sizes = parseReleaseAssetSizes([
      { ...asset("multica-desktop-0.8.1-mac-arm64.dmg"), size: 248_000_000 },
      { ...asset("multica-desktop-0.8.1-linux-x86_64.AppImage"), size: 249_000_000 },
      { ...asset("multica-desktop-0.8.1-mac-arm64.dmg.blockmap"), size: 260_000 },
      asset("multica-desktop-0.8.1-windows-x64.exe"),
    ]);

    expect(sizes).toEqual({ macArm64Dmg: 248_000_000, linuxAmd64AppImage: 249_000_000 });
  });
});
