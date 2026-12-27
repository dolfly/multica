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
 * Self-hosted license management (DO-757). The entry is gated on the
 * daemon-setup target (self_host) and the owner/admin role; the write reuses
 * the DO-755 `PUT /api/cloud-subscriptions/license` backend.
 */
describe("BillingTab (self-hosted license management)", () => {
  beforeEach(() => {
    resetBillingTabTestState();
    // A clean self-hosted free workspace: no purchased seats, no Stripe.
    Object.assign(mocks.entitlements, { plan: "free", seats: 0, version: 1 });
    mocks.summary.seatCapacity = null;
    Object.assign(mocks.summary.availableActions, {
      checkout: false,
      portal: false,
      purchaseSeats: false,
      changePlan: false,
    });
  });

  const enableSelfHosted = () => {
    configStore.getState().setDaemonConfig({ daemonSetupTarget: "self_host" });
  };

  it("lets an owner change the plan and seats, then saves through the license API", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");

    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Business" }));

    const seats = screen.getByLabelText("Purchased seats");
    await user.clear(seats);
    await user.type(seats, "12");

    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(mocks.setLicense).toHaveBeenCalledWith({
        plan: "business",
        seats: 12,
      }),
    );
    await screen.findByText("Plan and seats updated.");
  });

  it("initializes the form from the loaded summary", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    Object.assign(mocks.entitlements, { plan: "pro", seats: 5, version: 3 });
    mocks.summary.seatCapacity = {
      purchased: 5,
      used: 4,
      reserved: 0,
      available: 1,
      overcommitted: false,
      version: 3,
      pendingQuantity: null,
      activePurchase: null,
    };
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    expect(screen.getByRole("combobox", { name: "Plan" })).toHaveTextContent(
      "Pro",
    );
    expect(screen.getByLabelText("Purchased seats")).toHaveValue(5);
  });

  it("hides the entry from a non-admin member", async () => {
    enableSelfHosted();
    mocks.memberRole = "member";
    renderWithI18n(<BillingTab />);

    await screen.findByText("Current plan");
    expect(screen.queryByText("Plan & seats")).not.toBeInTheDocument();
  });

  it("hides the entry on the managed cloud even for an owner", async () => {
    configStore.getState().setDaemonConfig({ daemonSetupTarget: "cloud" });
    mocks.memberRole = "owner";
    renderWithI18n(<BillingTab />);

    await screen.findByText("Current plan");
    expect(screen.queryByText("Plan & seats")).not.toBeInTheDocument();
  });

  it("disables Save for a paid plan with zero seats", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Pro" }));

    // Seats stay at the free plan's 0; a paid plan requires at least one.
    const save = screen.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    expect(mocks.setLicense).not.toHaveBeenCalled();
  });

  it("shows the server's 400 message when the license write is refused", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    mocks.setLicense.mockRejectedValueOnce(
      new ApiError(
        "a paid plan requires at least one purchased seat",
        400,
        "Bad Request",
        { error: "a paid plan requires at least one purchased seat" },
      ),
    );
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Scale" }));

    // Skip client-side validation by wiring the mutation directly? No — reach
    // the error path through a valid paid-plan seat count.
    const seats = screen.getByLabelText("Purchased seats");
    await user.clear(seats);
    await user.type(seats, "1");

    await user.click(screen.getByRole("button", { name: "Save" }));

    await screen.findByText("Couldn't update plan and seats");
    await screen.findByText(
      "a paid plan requires at least one purchased seat",
    );
    expect(mocks.setLicense).toHaveBeenCalledWith({ plan: "scale", seats: 1 });
  });

  it("falls back to a localized sentence when the failure has no readable message", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    mocks.setLicense.mockRejectedValueOnce(new Error("Failed to fetch"));
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Pro" }));
    const seats = screen.getByLabelText("Purchased seats");
    await user.clear(seats);
    await user.type(seats, "1");

    await user.click(screen.getByRole("button", { name: "Save" }));

    await screen.findByText("Couldn't update plan and seats");
    await screen.findByText(
      "Couldn't update the plan and seats. Retry in a moment.",
    );
  });

  it("switching back to free clears the seat count", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    Object.assign(mocks.entitlements, { plan: "pro", seats: 5, version: 3 });
    mocks.summary.seatCapacity = {
      purchased: 5,
      used: 4,
      reserved: 0,
      available: 1,
      overcommitted: false,
      version: 3,
      pendingQuantity: null,
      activePurchase: null,
    };
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    expect(screen.getByLabelText("Purchased seats")).toHaveValue(5);

    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Free" }));

    expect(screen.getByLabelText("Purchased seats")).toHaveValue(0);
    expect(screen.getByLabelText("Purchased seats")).toBeDisabled();
  });

  it("lets an admin change the plan and seats (TO, DO-757)", async () => {
    enableSelfHosted();
    mocks.memberRole = "admin";
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Pro" }));
    const seats = screen.getByLabelText("Purchased seats");
    await user.clear(seats);
    await user.type(seats, "3");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(mocks.setLicense).toHaveBeenCalledWith({ plan: "pro", seats: 3 }),
    );
    await screen.findByText("Plan and seats updated.");
  });

  it("disables Save for empty or fractional seat counts (TO, DO-757)", async () => {
    enableSelfHosted();
    mocks.memberRole = "owner";
    const user = userEvent.setup();
    renderWithI18n(<BillingTab />);

    await screen.findByText("Plan & seats");
    await user.click(screen.getByRole("combobox", { name: "Plan" }));
    await user.click(await screen.findByRole("option", { name: "Pro" }));

    const seats = screen.getByLabelText("Purchased seats");
    const save = screen.getByRole("button", { name: "Save" });

    // Paid plan with an emptied input reads as 0 seats: below the minimum.
    await user.clear(seats);
    expect(save).toBeDisabled();

    // Fractional seats are not a valid purchase quantity.
    await user.type(seats, "1.5");
    expect(save).toBeDisabled();

    // A whole seat count re-enables the write.
    await user.clear(seats);
    await user.type(seats, "2");
    expect(save).toBeEnabled();
    expect(mocks.setLicense).not.toHaveBeenCalled();
  });

  afterEach(() => {
    vi.clearAllMocks();
  });
});
