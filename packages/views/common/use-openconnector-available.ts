"use client";

import { useQuery } from "@tanstack/react-query";
import { ApiError, errorCode } from "@multica/core/api";
import { openConnectorProvidersOptions } from "@multica/core/openconnector";

/**
 * Whether the self-hosted OpenConnector channel is configured on this server
 * (DO-753). A pending or failed read still counts as available — only an
 * explicit "openconnector_not_configured" hides the surface, so a transient
 * error never removes it.
 */
export function useOpenConnectorAvailable(): boolean {
  const providers = useQuery(openConnectorProvidersOptions());
  return (
    errorCode(providers.error) !== "openconnector_not_configured" &&
    !(providers.error instanceof ApiError && providers.error.status === 503)
  );
}
