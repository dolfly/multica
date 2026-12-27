import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { openExternal } from "../../platform";
import { renderWithI18n } from "../../test/i18n";
import { OpenConnectorPanel } from "./openconnector-panel";

vi.mock("@multica/core/api", () => ({ api: {
  listOpenConnectorProviders: vi.fn(),
  listOpenConnectorConnections: vi.fn(),
  openConnectorConnectInit: vi.fn(),
  deleteOpenConnectorConnection: vi.fn(),
} }));
vi.mock("../../platform", () => ({ openExternal: vi.fn() }));

function renderPanel() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return renderWithI18n(
    <QueryClientProvider client={qc}>
      <OpenConnectorPanel />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.mocked(api.listOpenConnectorProviders).mockResolvedValue([
    { slug: "github", name: "GitHub", category: "Developer tools", connectable: true, connect_method: "oauth" },
    { slug: "airtable", name: "Airtable", category: "Productivity", connectable: true, connect_method: "oauth" },
    { slug: "openweather", name: "OpenWeather", category: "Data", connectable: true, connect_method: "key" },
  ]);
  vi.mocked(api.listOpenConnectorConnections).mockResolvedValue([
    { id: "conn-1", service: "notion", status: "active", display_name: "Notion" },
  ]);
  vi.mocked(api.openConnectorConnectInit).mockResolvedValue({
    redirect_url: "https://example.com/oauth",
  });
  vi.mocked(api.deleteOpenConnectorConnection).mockResolvedValue(undefined);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("OpenConnectorPanel", () => {
  it("lists connections and providers grouped by category", async () => {
    renderPanel();
    await screen.findByText("Airtable");
    expect(screen.getByText("Notion")).toBeDefined();
    expect(screen.getByText("notion")).toBeDefined();
    // Category group headers are rendered (the same string also appears as
    // a <select> option, so query the heading role specifically).
    expect(screen.getByRole("heading", { name: /Developer tools/ })).toBeDefined();
    expect(screen.getByRole("heading", { name: /Productivity/ })).toBeDefined();
  });

  it("shows a console hint instead of a Connect button for api-key providers", async () => {
    renderPanel();
    await screen.findByText("OpenWeather");
    expect(screen.getByText("Connect in the OpenConnector console")).toBeDefined();
    // Only the two OAuth providers offer a one-click connect.
    expect(screen.getAllByRole("button", { name: /^Connect$/ })).toHaveLength(2);
  });

  it("starts a connect flow and opens the authorization URL", async () => {
    const user = userEvent.setup();
    renderPanel();
    await screen.findByText("Airtable");
    // Providers render in catalog order; airtable is the second Connect button.
    await user.click(screen.getAllByRole("button", { name: /^Connect$/ })[1]!);
    await waitFor(() => expect(api.openConnectorConnectInit).toHaveBeenCalledWith("airtable"));
    expect(openExternal).toHaveBeenCalledWith("https://example.com/oauth", { webTarget: "same-tab" });
  });

  it("disconnects a provider", async () => {
    const user = userEvent.setup();
    renderPanel();
    await screen.findByText("Notion");
    await user.click(screen.getByRole("button", { name: "Disconnect" }));
    await waitFor(() => expect(api.deleteOpenConnectorConnection).toHaveBeenCalledWith("notion"));
  });
});
