// TO (DO-761 rd_test) supplementary connect-dialog cases, complementing the
// dev-covered happy paths in connect-app-dialog.test.tsx: single-channel
// gateway OAuth (no selector), key-input validation gating, the rejected-key
// error path, and the hosted-channel default on dual-channel apps.
import { describe, expect, it, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nProvider } from "@multica/core/i18n/react";
import enSettings from "../locales/en/settings.json";
import enBilling from "../locales/en/billing.json";

const {
  mockConnectApp,
  mockOpenExternal,
  mockOpenConnectorConnectInit,
  mockOpenConnectorConnectAPIKey,
  mockToastSuccess,
  mockToastError,
  platformState,
} = vi.hoisted(() => ({
  mockConnectApp: vi.fn(),
  mockOpenExternal: vi.fn(),
  mockOpenConnectorConnectInit: vi.fn(),
  mockOpenConnectorConnectAPIKey: vi.fn(),
  mockToastSuccess: vi.fn(),
  mockToastError: vi.fn(),
  platformState: { desktop: false },
}));

vi.mock("sonner", () => ({
  toast: { success: mockToastSuccess, error: mockToastError },
}));

vi.mock("@multica/core/api", () => ({
  // The billing helper checks `error instanceof ApiError` on the failure
  // path; a plain stub class keeps that check working for non-API errors.
  ApiError: class ApiError extends Error {},
  api: {
    connectApp: mockConnectApp,
    openConnectorConnectInit: mockOpenConnectorConnectInit,
    openConnectorConnectAPIKey: mockOpenConnectorConnectAPIKey,
    getAppsOverview: vi.fn().mockResolvedValue({
      catalog_mode: "all",
      allowed_toolkits: [],
      team_connections: [],
      personal_connections: [],
      agent_apps: [],
    }),
  },
}));

vi.mock("@multica/core/hooks", () => ({
  useWorkspaceId: () => "ws-1",
}));

vi.mock("@multica/core/workspace/hooks", () => ({
  useActorName: () => ({ getActorName: () => "Agent" }),
}));

vi.mock("@multica/core/auth", () => ({
  useAuthStore: (selector: (s: { user: { id: string } | null }) => unknown) =>
    selector({ user: { id: "user-1" } }),
}));

vi.mock("../navigation", () => ({
  useNavigation: () => ({
    pathname: "/acme/apps",
    search: "",
    searchParams: new URLSearchParams(),
    hash: "",
    push: vi.fn(),
    replace: vi.fn(),
  }),
  currentPath: ({ pathname, search }: { pathname: string; search?: string }) =>
    `${pathname}${search ? `?${search}` : ""}`,
}));

vi.mock("../platform", () => ({
  isDesktopShell: () => platformState.desktop,
  openExternal: mockOpenExternal,
}));

import { ConnectAppDialog } from "./connect-app-dialog";

function renderDialog(
  onOpenChange = vi.fn(),
  props: Partial<Parameters<typeof ConnectAppDialog>[0]> = {},
) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={qc}>
      <I18nProvider
        locale="en"
        resources={{ en: { settings: enSettings, billing: enBilling } }}
      >
        <ConnectAppDialog
          open
          onOpenChange={onOpenChange}
          scope="personal"
          slug="gmail"
          name="Gmail"
          {...props}
        />
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("ConnectAppDialog (DO-761 TO supplementary)", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    platformState.desktop = false;
    mockConnectApp.mockResolvedValue({
      redirect_url: "https://example.com/auth",
    });
  });

  it("connects a gateway-only OAuth app without offering a channel choice", async () => {
    mockOpenConnectorConnectInit.mockResolvedValue({
      redirect_url: "https://oc.example.test/oauth",
    });
    renderDialog(vi.fn(), {
      slug: "airtable",
      name: "Airtable",
      channels: [{ channel: "openconnector", connect_method: "oauth" }],
    });

    // Single channel: no "Connect through" selector at all.
    expect(
      screen.queryByText(
        enSettings.connected_apps.openconnector.channel_choice_title,
      ),
    ).toBeNull();
    expect(screen.queryByRole("button", { name: /Hosted apps/ })).toBeNull();

    await userEvent.click(
      screen.getByRole("button", {
        name: enSettings.connected_apps.disclosure.continue,
      }),
    );

    await waitFor(() => {
      expect(mockOpenConnectorConnectInit).toHaveBeenCalledWith("airtable", {
        returnTo: "/acme/apps",
        desktop: false,
      });
    });
    expect(mockConnectApp).not.toHaveBeenCalled();
    expect(mockOpenExternal).toHaveBeenCalledWith(
      "https://oc.example.test/oauth",
      { webTarget: "same-tab" },
    );
  });

  it("keeps the key connect button disabled until a non-blank key is entered", async () => {
    const user = userEvent.setup();
    renderDialog(vi.fn(), {
      slug: "openweather",
      name: "OpenWeather",
      channels: [{ channel: "openconnector", connect_method: "key" }],
    });

    const connect = screen.getByRole("button", {
      name: enSettings.connected_apps.openconnector.key_continue,
    });
    expect(connect).toBeDisabled();

    await user.type(
      screen.getByLabelText(enSettings.connected_apps.openconnector.key_label),
      "   ",
    );
    expect(connect).toBeDisabled();
    expect(mockOpenConnectorConnectAPIKey).not.toHaveBeenCalled();

    await user.clear(
      screen.getByLabelText(enSettings.connected_apps.openconnector.key_label),
    );
    await user.type(
      screen.getByLabelText(enSettings.connected_apps.openconnector.key_label),
      "ow-key",
    );
    expect(connect).toBeEnabled();
  });

  it("surfaces the gateway's rejection reason and keeps the dialog open", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    mockOpenConnectorConnectAPIKey.mockRejectedValue(
      new Error("credential verification failed: invalid api key"),
    );
    renderDialog(onOpenChange, {
      slug: "openweather",
      name: "OpenWeather",
      channels: [{ channel: "openconnector", connect_method: "key" }],
    });

    await user.type(
      screen.getByLabelText(enSettings.connected_apps.openconnector.key_label),
      "bad-key",
    );
    await user.click(
      screen.getByRole("button", {
        name: enSettings.connected_apps.openconnector.key_continue,
      }),
    );

    await waitFor(() => {
      expect(mockToastError).toHaveBeenCalledWith(
        "credential verification failed: invalid api key",
      );
    });
    // Failed connect must not close the dialog or report success.
    expect(onOpenChange).not.toHaveBeenCalledWith(false);
    expect(mockToastSuccess).not.toHaveBeenCalled();
  });

  it("defaults a dual-channel app to the hosted channel", async () => {
    mockOpenConnectorConnectInit.mockResolvedValue({
      redirect_url: "https://oc.example.test/oauth",
    });
    renderDialog(vi.fn(), {
      slug: "github",
      name: "GitHub",
      channels: [
        { channel: "composio", connect_method: "oauth" },
        { channel: "openconnector", connect_method: "oauth" },
      ],
    });

    // Both channel options render; the member picked nothing yet.
    screen.getByRole("button", { name: /Hosted apps/ });
    screen.getByRole("button", { name: /Self-hosted gateway/ });

    await userEvent.click(
      screen.getByRole("button", {
        name: enSettings.connected_apps.disclosure.continue,
      }),
    );

    await waitFor(() => {
      expect(mockConnectApp).toHaveBeenCalledWith(
        "personal",
        "github",
        "/acme/apps",
        undefined,
      );
    });
    expect(mockOpenConnectorConnectInit).not.toHaveBeenCalled();
  });
});
