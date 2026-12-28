import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { renderWithI18n } from "../../test/i18n";
import { OpenConnectorPanel } from "./openconnector-panel";

vi.mock("@multica/core/api", () => ({ api: {
  listOpenConnectorConnections: vi.fn(),
  deleteOpenConnectorConnection: vi.fn(),
} }));

function renderPanel() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return renderWithI18n(
    <QueryClientProvider client={qc}>
      <OpenConnectorPanel />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.mocked(api.listOpenConnectorConnections).mockResolvedValue([
    { id: "conn-1", service: "notion", status: "active", display_name: "Notion" },
  ]);
  vi.mocked(api.deleteOpenConnectorConnection).mockResolvedValue(undefined);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("OpenConnectorPanel", () => {
  it("lists active connections with their service slug", async () => {
    renderPanel();
    await screen.findByText("Notion");
    expect(screen.getByText("notion")).toBeDefined();
  });

  it("shows the empty state when there are no connections", async () => {
    vi.mocked(api.listOpenConnectorConnections).mockResolvedValue([]);
    renderPanel();
    await screen.findByText("No connected apps yet.");
  });

  it("disconnects a provider", async () => {
    const user = userEvent.setup();
    renderPanel();
    await screen.findByText("Notion");
    await user.click(screen.getByRole("button", { name: "Disconnect" }));
    await waitFor(() => expect(api.deleteOpenConnectorConnection).toHaveBeenCalledWith("notion"));
  });
});
