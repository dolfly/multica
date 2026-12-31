import { describe, expect, it } from "vitest";
import {
  DEFAULT_INSTALL_BRANCH,
  DEFAULT_INSTALL_REPO,
  buildCliInstallCommands,
  rawInstallScriptUrl,
  resolveInstallBranch,
  resolveInstallRepo,
} from "./install-source";

describe("install-source", () => {
  it("defaults to the fork repo and its `dev` branch", () => {
    expect(resolveInstallRepo({})).toBe(DEFAULT_INSTALL_REPO);
    expect(DEFAULT_INSTALL_REPO).toBe("dolfly/multica");
    expect(resolveInstallBranch({})).toBe(DEFAULT_INSTALL_BRANCH);
    // The fork keeps `main` as an upstream mirror; fork changes land on `dev`.
    expect(DEFAULT_INSTALL_BRANCH).toBe("dev");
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
  ])("rejects an invalid repo override %j", (value) => {
    expect(resolveInstallRepo({ NEXT_PUBLIC_MULTICA_REPO: value })).toBe(
      DEFAULT_INSTALL_REPO,
    );
  });

  it("honours a valid NEXT_PUBLIC_MULTICA_REPO_BRANCH override", () => {
    expect(
      resolveInstallBranch({ NEXT_PUBLIC_MULTICA_REPO_BRANCH: "release/v1" }),
    ).toBe("release/v1");
  });

  it.each(["", "   ", "has space", "dev/../evil"])(
    "rejects an invalid branch override %j",
    (value) => {
      expect(resolveInstallBranch({ NEXT_PUBLIC_MULTICA_REPO_BRANCH: value })).toBe(
        DEFAULT_INSTALL_BRANCH,
      );
    },
  );

  it("builds raw script URLs from the repo and `dev` branch", () => {
    expect(rawInstallScriptUrl("dolfly/multica", "install.sh")).toBe(
      "https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.sh",
    );
    expect(rawInstallScriptUrl("dolfly/multica", "install.ps1")).toBe(
      "https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.ps1",
    );
  });

  it("builds raw script URLs on an explicit branch", () => {
    expect(
      rawInstallScriptUrl("acme/selfhost", "install.sh", "release/v1"),
    ).toBe(
      "https://raw.githubusercontent.com/acme/selfhost/release/v1/scripts/install.sh",
    );
  });

  it("builds the one-line install commands", () => {
    const commands = buildCliInstallCommands("dolfly/multica", "dev");
    expect(commands.macosLinux).toBe(
      "curl -fsSL https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.sh | bash",
    );
    expect(commands.windows).toBe(
      "irm https://raw.githubusercontent.com/dolfly/multica/dev/scripts/install.ps1 | iex",
    );
    // The Homebrew tap owner follows the repo owner.
    expect(commands.homebrew).toBe("brew install dolfly/tap/multica");
  });

  it("derives the Homebrew tap owner from the repo", () => {
    expect(buildCliInstallCommands("acme/selfhost", "dev").homebrew).toBe(
      "brew install acme/tap/multica",
    );
  });
});
