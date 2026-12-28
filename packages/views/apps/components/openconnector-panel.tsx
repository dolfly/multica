"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Loader2, Plug, Trash2 } from "@multica/ui/icons";
import { Button } from "@multica/ui/components/ui/button";
import { Skeleton } from "@multica/ui/components/ui/skeleton";
import { api } from "@multica/core/api";
import { openConnectorConnectionsOptions, openConnectorKeys } from "@multica/core/openconnector";
import { useT } from "../../i18n";

/**
 * The self-hosted OpenConnector channel (DO-753): lists the user's active
 * connections with disconnect. Providers are no longer listed here — the
 * unified app directory (DO-753-B) is the single catalog, and connecting
 * happens through ConnectAppDialog (OAuth redirect or inline API key).
 */
export function OpenConnectorPanel() {
  const { t } = useT("settings");
  const qc = useQueryClient();
  const connections = useQuery(openConnectorConnectionsOptions());

  const disconnect = useMutation({
    mutationFn: (service: string) => api.deleteOpenConnectorConnection(service),
    onSettled: () => qc.invalidateQueries({ queryKey: openConnectorKeys.connections() }),
  });

  const conns = connections.data ?? [];

  return (
    <section className="space-y-4 rounded-xl border border-surface-border p-4">
      <header className="flex items-center gap-2">
        <Plug aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
        <h3 className="text-body font-semibold">{t(($) => $.connected_apps.openconnector.title)}</h3>
      </header>
      <p className="text-caption text-muted-foreground">
        {t(($) => $.connected_apps.openconnector.description)}
      </p>

      <div className="space-y-2">
        <h4 className="text-caption font-medium uppercase tracking-wide text-muted-foreground">
          {t(($) => $.connected_apps.openconnector.connections)}
        </h4>
        {connections.isPending ? (
          <Skeleton aria-hidden="true" className="h-9 w-full" />
        ) : conns.length === 0 ? (
          <p className="text-caption text-muted-foreground">
            {t(($) => $.connected_apps.openconnector.no_connections)}
          </p>
        ) : (
          <ul className="space-y-1">
            {conns.map((c) => (
              <li
                key={c.id}
                className="flex items-center justify-between gap-2 rounded-lg bg-muted/60 px-3 py-2"
              >
                <div className="min-w-0">
                  <p className="truncate text-body font-medium">{c.display_name || c.service}</p>
                  <p className="truncate text-caption text-muted-foreground">{c.service}</p>
                </div>
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={t(($) => $.connected_apps.openconnector.disconnect)}
                  disabled={disconnect.isPending}
                  onClick={() =>
                    disconnect.mutate(c.service, {
                      onSuccess: () => toast.success(t(($) => $.connected_apps.toast_disconnected)),
                      onError: (e: unknown) =>
                        toast.error(
                          e instanceof Error && e.message
                            ? e.message
                            : t(($) => $.connected_apps.toast_failed),
                        ),
                    })
                  }
                >
                  {disconnect.isPending ? (
                    <Loader2 aria-hidden="true" className="size-3.5 animate-spin motion-reduce:animate-none" />
                  ) : (
                    <Trash2 aria-hidden="true" className="size-3.5" />
                  )}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
