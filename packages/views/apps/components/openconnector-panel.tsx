"use client";

import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ArrowUpRight, Loader2, Plug, Search, Trash2, X } from "@multica/ui/icons";
import { Button } from "@multica/ui/components/ui/button";
import { Skeleton } from "@multica/ui/components/ui/skeleton";
import { api } from "@multica/core/api";
import type { OpenConnectorProvider } from "@multica/core/types";
import {
  openConnectorConnectionsOptions,
  openConnectorKeys,
  openConnectorProvidersOptions,
} from "@multica/core/openconnector";
import { isImeComposing } from "@multica/core/utils";
import { useT } from "../../i18n";
import { openExternal } from "../../platform";

/** How many providers to render before asking the user to narrow with search
 * or a category. The catalog has 1700+ providers; grouping alone cannot make
 * that browseable, so an explicit cap beats an arbitrary silent truncation. */
const PAGE = 300;

/**
 * The self-hosted OpenConnector channel (DO-753): lists the user's connections
 * with disconnect, and the provider catalog grouped by category with connect.
 * OpenConnector is single-tenant, so — unlike the Composio directory — there
 * are no team/personal scopes or agent-app assignments here. Only OAuth
 * providers offer a one-click connect; api-key providers are connected in the
 * OpenConnector console and Multica reads them live.
 */
export function OpenConnectorPanel() {
  const { t } = useT("settings");
  const qc = useQueryClient();
  const connections = useQuery(openConnectorConnectionsOptions());
  const providers = useQuery(openConnectorProvidersOptions());
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("");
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

  // Distinct provider categories, largest first.
  const categories = useMemo(() => {
    const counts = new Map<string, number>();
    for (const p of providers.data ?? []) {
      const c = categoryOf(p);
      if (!c) continue;
      counts.set(c, (counts.get(c) ?? 0) + 1);
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .map(([c]) => c);
  }, [providers.data]);

  const filtered = useMemo(() => {
    const all = providers.data ?? [];
    return all.filter((p) => {
      if (needle && !p.slug.toLowerCase().includes(needle) && !p.name.toLowerCase().includes(needle)) return false;
      if (category && categoryOf(p) !== category) return false;
      return true;
    });
  }, [providers.data, needle, category]);

  const groups = useMemo(() => {
    const byCategory = new Map<string, OpenConnectorProvider[]>();
    for (const p of filtered.slice(0, PAGE)) {
      const c = categoryOf(p) || t(($) => $.connected_apps.openconnector.other);
      const list = byCategory.get(c);
      if (list) list.push(p);
      else byCategory.set(c, [p]);
    }
    return [...byCategory.entries()];
  }, [filtered, t]);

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
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-caption font-medium uppercase tracking-wide text-muted-foreground">
            {t(($) => $.connected_apps.openconnector.catalog)}
          </h4>
        </div>
        <div className="flex flex-col gap-2 sm:flex-row">
          <div className="relative min-w-0 flex-1">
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
          <select
            value={category}
            onChange={(event) => setCategory(event.target.value)}
            aria-label={t(($) => $.connected_apps.openconnector.category_label)}
            className="h-8 shrink-0 rounded-lg border border-input bg-background px-2 text-body focus-visible:outline-2 focus-visible:outline-ring sm:w-44"
          >
            <option value="">{t(($) => $.connected_apps.openconnector.category_all)}</option>
            {categories.map((c) => (
              <option key={c} value={c}>
                {c}
              </option>
            ))}
          </select>
        </div>

        {providers.isPending ? (
          <Skeleton aria-hidden="true" className="h-24 w-full" />
        ) : (
          <div className="max-h-72 space-y-3 overflow-y-auto">
            {groups.map(([name, items]) => (
              <div key={name} className="space-y-1">
                <h5 className="sticky top-0 bg-background px-1 text-caption font-medium text-muted-foreground">
                  {name} <span className="text-muted-foreground/70">({items.length})</span>
                </h5>
                <ul className="space-y-1">
                  {items.map((p) => (
                    <li
                      key={p.slug}
                      className="flex items-center justify-between gap-2 rounded-lg px-3 py-1.5 hover:bg-surface-hover"
                    >
                      <div className="min-w-0">
                        <p className="truncate text-body">{p.name}</p>
                        <p className="truncate text-caption text-muted-foreground">{p.slug}</p>
                      </div>
                      {p.connect_method === "key" ? (
                        <span className="shrink-0 text-caption text-muted-foreground">
                          {t(($) => $.connected_apps.openconnector.connect_in_console)}
                        </span>
                      ) : (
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
                      )}
                    </li>
                  ))}
                </ul>
              </div>
            ))}
            {filtered.length > PAGE && (
              <p className="px-1 text-caption text-muted-foreground">
                {t(($) => $.connected_apps.openconnector.showing, { shown: PAGE, total: filtered.length })}
              </p>
            )}
          </div>
        )}
      </div>
    </section>
  );
}

function categoryOf(provider: OpenConnectorProvider): string {
  return (provider.category ?? "").trim();
}
