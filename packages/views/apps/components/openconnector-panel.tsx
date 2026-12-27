"use client";

import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ArrowUpRight, Loader2, Plug, Search, Trash2, X } from "@multica/ui/icons";
import { Button } from "@multica/ui/components/ui/button";
import { Skeleton } from "@multica/ui/components/ui/skeleton";
import { api } from "@multica/core/api";
import {
  openConnectorConnectionsOptions,
  openConnectorKeys,
  openConnectorProvidersOptions,
} from "@multica/core/openconnector";
import { isImeComposing } from "@multica/core/utils";
import { useT } from "../../i18n";
import { openExternal } from "../../platform";

/**
 * The self-hosted OpenConnector channel (DO-753): lists the user's connections
 * with disconnect, and the provider catalog with connect. OpenConnector is
 * single-tenant, so — unlike the Composio directory — there are no team/personal
 * scopes or agent-app assignments here.
 */
export function OpenConnectorPanel() {
  const { t } = useT("settings");
  const qc = useQueryClient();
  const connections = useQuery(openConnectorConnectionsOptions());
  const providers = useQuery(openConnectorProvidersOptions());
  const [query, setQuery] = useState("");
  const [connecting, setConnecting] = useState<string | null>(null);

  const disconnect = useMutation({
    mutationFn: (service: string) => api.deleteOpenConnectorConnection(service),
    onSettled: () => qc.invalidateQueries({ queryKey: openConnectorKeys.connections() }),
  });

  const connect = async (slug: string) => {
    setConnecting(slug);
    try {
      const { redirect_url } = await api.openConnectorConnectInit(slug);
      openExternal(redirect_url, { webTarget: "same-tab" });
    } catch (e) {
      toast.error(e instanceof Error && e.message ? e.message : t(($) => $.connected_apps.toast_failed));
      setConnecting(null);
    }
  };

  const needle = query.trim().toLowerCase();
  const list = useMemo(() => {
    const all = providers.data ?? [];
    if (!needle) return all;
    return all.filter(
      (p) => p.slug.toLowerCase().includes(needle) || p.name.toLowerCase().includes(needle),
    );
  }, [providers.data, needle]);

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

      <div className="space-y-2">
        <h4 className="text-caption font-medium uppercase tracking-wide text-muted-foreground">
          {t(($) => $.connected_apps.openconnector.catalog)}
        </h4>
        <div className="relative">
          <Search
            aria-hidden="true"
            className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
          />
          <input
            type="search"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Escape" && query && !isImeComposing(event)) {
                event.preventDefault();
                setQuery("");
              }
            }}
            placeholder={t(($) => $.connected_apps.openconnector.search)}
            aria-label={t(($) => $.connected_apps.openconnector.search)}
            className="h-8 w-full rounded-lg border border-input bg-transparent pl-[37px] pr-8 text-body outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring dark:bg-input/30 [&::-webkit-search-cancel-button]:hidden"
          />
          {query ? (
            <button
              type="button"
              onClick={() => setQuery("")}
              aria-label={t(($) => $.page.search_clear)}
              className="absolute right-1.5 top-1/2 flex size-6 -translate-y-1/2 items-center justify-center rounded-md text-muted-foreground hover:bg-surface-hover hover:text-foreground"
            >
              <X className="size-3.5" aria-hidden="true" />
            </button>
          ) : null}
        </div>
        {providers.isPending ? (
          <Skeleton aria-hidden="true" className="h-24 w-full" />
        ) : (
          <ul className="max-h-72 space-y-1 overflow-y-auto">
            {list.slice(0, 100).map((p) => (
              <li
                key={p.slug}
                className="flex items-center justify-between gap-2 rounded-lg px-3 py-1.5 hover:bg-surface-hover"
              >
                <div className="min-w-0">
                  <p className="truncate text-body">{p.name}</p>
                  <p className="truncate text-caption text-muted-foreground">{p.slug}</p>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={connecting === p.slug}
                  onClick={() => void connect(p.slug)}
                >
                  {connecting === p.slug ? (
                    <Loader2 aria-hidden="true" className="size-3.5 animate-spin motion-reduce:animate-none" />
                  ) : (
                    <ArrowUpRight aria-hidden="true" className="size-3.5" />
                  )}
                  {t(($) => $.connected_apps.openconnector.connect)}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
