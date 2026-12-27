import {
  mocks,
  resetBillingTabTestState,
} from "../../test/billing-tab-harness";
import { BillingTab } from "./billing-tab";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@multica/core/api";
import { configStore } from "@multica/core/config";
import { renderWithI18n } from "../../test/i18n";

/**
 * Self-hosted license mode (DO-757). The entry is gated on the daemon-setup
 * target (self_host) and the owner/admin role; the write applies a signed
 * license string through `PUT /api/cloud-subscriptions/license`.
 */
describe("BillingTab (self-hosted license mode)", () => {
  beforeEach(() => {
    resetBillingTabTestState();
    // A clean self-hosted free workspace.
    Object.assign(mocks.entitlements, { plan: "free", seats: 0, version: 1 });
    mocks.summary.seatCapacity = null;
    mocks.summary.license = null;
    Object.assign(mocks.summary.availableActions, {
      checkout: false,
      portal: false,
      purchaseSeats: false,
      changePlan: false,
    });
  });

  afterEach(() => {
    vi.clearAllMocks();
  });

  const enableSelfHosted = () => {
    configStore.getState().setDaemonConfig({ daemonSetupTarget: "self_host" });
  };

  it("lets an owner apply a license and saves it through the license API", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByRole("heading", { name: "License" });

    const input = screen.getByRole("textbox", { name: "License" });
    await user.type(input, "  MULTICA-LIC1.abc.def  ");

    await user.click(screen.getByRole("button", { name: "Apply" }));

    await waitFor(() =>
      expect(mocks.setLicense).toHaveBeenCalledWith({
        license: "MULTICA-LIC1.abc.def",
      }),
    );
    await screen.findByText("License applied.");
  });

  it("hides the entry from a non-admin member", async () => {
    enableSelfHosted();
    mocks.memberRole = "member";
    renderWithI18n(<BillingTab />);

    await screen.findByText("Current plan");
    expect(screen.queryByRole("heading", { name: "License" })).not.toBeInTheDocument();
  });

  it("hides the entry on the managed cloud even for an owner", async () => {
    configStore.getState().setDaemonConfig({ daemonSetupTarget: "cloud" });
    mocks.memberRole = "owner";
    renderWithI18n(<BillingTab />);

    await screen.findByText("Current plan");
    expect(screen.queryByRole("heading", { name: "License" })).not.toBeInTheDocument();
  });

  it("disables Apply for an empty license", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    renderWithI18n(<BillingTab />);

    await screen.findByRole("heading", { name: "License" });
    expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled();
    expect(mocks.setLicense).not.toHaveBeenCalled();
  });

  it("shows the server's 400 message when the license is refused", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    mocks.setLicense.mockRejectedValueOnce(
      new ApiError("invalid license", 400, "Bad Request", {
        error: "invalid license",
      }),
    );
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByRole("heading", { name: "License" });
    await user.type(screen.getByRole("textbox", { name: "License" }), "not-a-license");
    await user.click(screen.getByRole("button", { name: "Apply" }));

    await screen.findByText("Couldn't apply the license");
    await screen.findByText("invalid license");
  });

  it("falls back to a localized sentence when the failure has no readable message", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    mocks.setLicense.mockRejectedValueOnce(new Error("Failed to fetch"));
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByRole("heading", { name: "License" });
    await user.type(screen.getByRole("textbox", { name: "License" }), "MULTICA-LIC1.abc.def");
    await user.click(screen.getByRole("button", { name: "Apply" }));

    await screen.findByText("Couldn't apply the license");
    await screen.findByText("Couldn't apply the license. Retry in a moment.");
  });

  it("shows the applied license id, expiry and note from the summary", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    Object.assign(mocks.entitlements, { plan: "pro", seats: 5, version: 3 });
    mocks.summary.license = {
      id: "lic-1",
      expiresAt: "2030-02-01T00:00:00Z",
      note: "order-1",
    };
    renderWithI18n(<BillingTab />);

    await screen.findByText("Current license: lic-1");
    expect(screen.getByText(/Expires/)).toBeInTheDocument();
    expect(screen.getByText("order-1")).toBeInTheDocument();
  });
});
