import { queryOptions } from "@tanstack/react-query";
import { api } from "../api";

/** Query-key namespace for OpenConnector integration data (DO-753). */
export const openConnectorKeys = {
  all: ["openconnector"] as const,
  providers: () => [...openConnectorKeys.all, "providers"] as const,
  connections: () => [...openConnectorKeys.all, "connections"] as const,
};

/** The self-hosted OpenConnector providers. The catalog changes rarely, so a
 * long staleTime avoids refetching on every Settings mount. */
export const openConnectorProvidersOptions = () =>
  queryOptions({
    queryKey: openConnectorKeys.providers(),
    queryFn: () => api.listOpenConnectorProviders(),
    staleTime: 5 * 60 * 1000,
  });

/** The user's active OpenConnector connections. */
export const openConnectorConnectionsOptions = () =>
  queryOptions({
    queryKey: openConnectorKeys.connections(),
    queryFn: () => api.listOpenConnectorConnections(),
  });
