/** An OpenConnector provider as surfaced by GET /api/integrations/openconnector/providers.
 *
 * Wire shape mirrors `OpenConnectorProviderResponse` in
 * `server/internal/handler/integrations_openconnector.go`. New fields the
 * backend adds later MUST stay optional so older desktop builds keep parsing. */
export interface OpenConnectorProvider {
  /** The stable provider service slug (e.g. "github"). */
  slug: string;
  name: string;
  category?: string;
  connectable: boolean;
  /** "oauth" or "key" — how a member connects this provider. */
  connect_method?: string;
}

/** An OpenConnector connection as surfaced by
 * GET /api/integrations/openconnector/connections. */
export interface OpenConnectorConnection {
  id: string;
  service: string;
  status: string;
  display_name: string;
}

/** Response of POST /api/integrations/openconnector/connect/init — the provider
 * authorization URL the browser is redirected to. */
export interface OpenConnectorConnectInitResponse {
  redirect_url: string;
}
