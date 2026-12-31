import { describe, expect, it } from "vitest";
import {
  DEFAULT_INSTALL_REPO,
  buildCliInstallCommands,
  rawInstallScriptUrl,
  resolveInstallRepo,
} from "./install-source";

describe("install-source", () => {
  it("defaults to the fork repo", () => {
    expect(resolveInstallRepo({})).toBe(DEFAULT_INSTALL_REPO);
    expect(DEFAULT_INSTALL_REPO).toBe("dolfly/multica");
  });

  it("honours a valid NEXT_PUBLIC_MULTICA_REPO override", () => {
    expect(
      resolveInstallRepo({ NEXT_PUBLIC_MULTICA_REPO: "acme/selfhost" }),
    ).toBe("acme/selfhost");
  });

  it.each([
    "",
    "   ",
    "not-a-repo",
    "missing-slash",
    "with space/repo",
    "owner/../repo",
  ])("rejects an invalid override %j", (value) => {
    expect(resolveInstallRepo({ NEXT_PUBLIC_MULTICA_REPO: value })).toBe(
      DEFAULT_INSTALL_REPO,
    );
  });

  it("builds raw script URLs from the repo", () => {
    expect(rawInstallScriptUrl("dolfly/multica", "install.sh")).toBe(
      "https://raw.githubusercontent.com/dolfly/multica/main/scripts/install.sh",
    );
    expect(rawInstallScriptUrl("dolfly/multica", "install.ps1")).toBe(
      "https://raw.githubusercontent.com/dolfly/multica/main/scripts/install.ps1",
    );
  });

  it("builds the one-line install commands", () => {
    const commands = buildCliInstallCommands("dolfly/multica");
    expect(commands.macosLinux).toBe(
      "curl -fsSL https://raw.githubusercontent.com/dolfly/multica/main/scripts/install.sh | bash",
    );
    expect(commands.windows).toBe(
      "irm https://raw.githubusercontent.com/dolfly/multica/main/scripts/install.ps1 | iex",
    );
  });
});
