"use client";

import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ArrowUpRight, Bot, Check, KeyRound, Loader2, Lock, Users } from "@multica/ui/icons";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@multica/ui/components/ui/dialog";
import { api } from "@multica/core/api";
import { useWorkspaceId } from "@multica/core/hooks";
import { refreshFeaturesOnLockedError } from "@multica/core/billing";
import { appsOverviewOptions } from "@multica/core/connected-apps";
import { openConnectorKeys } from "@multica/core/openconnector";
import { useActorName } from "@multica/core/workspace/hooks";
import type { AppAccountScope, AppActionClass, AppChannelEntry, AppChannelName } from "@multica/core/types";
import { cn } from "@multica/ui/lib/utils";
import { ComposioToolkitLogo } from "./composio-toolkit-logo";
import { ConnectLarkAppDialog } from "./connect-lark-app-dialog";
import { useViewerAppsOverview } from "./use-viewer-apps-overview";
import { usePaidFeatureErrorMessage } from "../billing";
import { useT } from "../i18n";
import { currentPath, useNavigation } from "../navigation";
import { isDesktopShell, openExternal } from "../platform";

const CLASSES: readonly AppActionClass[] = ["read", "write", "send", "delete", "share"];

/**
 * Says what agents will be able to do with an account before the hosted
 * connect flow starts: agents act without asking, and who the account is
 * visible to. Every place that starts a connection goes through it.
 *
 * Apps the unified directory (DO-753-B) reports on both channels pass
 * `channels`; the dialog then lets the member pick which side connects, and
 * for a key-typed OpenConnector channel collects the API key inline instead of
 * redirecting.
 */
export function ConnectAppDialog({
  open,
  onOpenChange,
  scope,
  slug,
  name,
  logo,
  returnTo,
  initialStep,
  requestedScopes,
  channels,
  connectMethod,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  scope: AppAccountScope;
  slug: string;
  name: string;
  logo?: string;
  /** App path to come back to; defaults to the current page. */
  returnTo?: string;
  /** Optional starting step for native Lark / Feishu CLI apps ("auth" skips app creation). */
  initialStep?: "disclosure" | "auth";
  /** Optional incremental scopes to pre-include for Feishu / Lark re-authorization. */
  requestedScopes?: string[];
  /** Connect channels the app offers; empty means Composio only. */
  channels?: AppChannelEntry[];
  /** Default connect method when `channels` is absent. */
  connectMethod?: "oauth" | "key";
}) {
  if (slug.trim().toLowerCase() === "feishu") {
    return (
      <ConnectLarkAppDialog
        open={open}
        onOpenChange={onOpenChange}
        scope={scope}
        name={name}
        initialStep={initialStep}
        requestedScopes={requestedScopes}
      />
    );
  }
  return (
    <StandardConnectAppDialog
      open={open}
      onOpenChange={onOpenChange}
      scope={scope}
      slug={slug}
      name={name}
      logo={logo}
      returnTo={returnTo}
      channels={channels}
      connectMethod={connectMethod}
    />
  );
}

function StandardConnectAppDialog({
  open,
  onOpenChange,
  scope,
  slug,
  name,
  logo,
  returnTo,
  channels,
  connectMethod,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  scope: AppAccountScope;
  slug: string;
  name: string;
  logo?: string;
  returnTo?: string;
  channels?: AppChannelEntry[];
  connectMethod?: "oauth" | "key";
}) {
  const { t } = useT("settings");
  const wsId = useWorkspaceId();
  const navigation = useNavigation();
  const { getActorName } = useActorName();
  const qc = useQueryClient();
  const paidFeatureError = usePaidFeatureErrorMessage();
  const overview = useQuery({ ...appsOverviewOptions(wsId), enabled: open });
  const viewerOverview = useViewerAppsOverview(wsId, overview.data);
  const [pending, setPending] = useState(false);

  const availableChannels: AppChannelEntry[] =
    channels && channels.length > 0
      ? channels
      : [{ channel: "composio", connect_method: connectMethod ?? "oauth" }];
  const [channel, setChannel] = useState<AppChannelName>(availableChannels[0]?.channel ?? "composio");
  const selected = availableChannels.find((c) => c.channel === channel) ?? availableChannels[0]!;
  const isKey = selected.channel === "openconnector" && selected.connect_method === "key";
  const [apiKey, setApiKey] = useState("");

  const agentNames = (viewerOverview?.agent_apps ?? [])
    .filter((a) => a.toolkit_slug === slug && a.account_scope === scope)
    .map((a) => getActorName("agent", a.agent_id));

  const finish = () => {
    setPending(false);
    onOpenChange(false);
  };

  const start = async () => {
    setPending(true);
    try {
      const target = returnTo ?? currentPath({ ...navigation, hash: "" });
      const desktop = isDesktopShell();
      if (selected.channel === "openconnector") {
        if (isKey) {
          await api.openConnectorConnectAPIKey(slug, apiKey.trim(), undefined, { scope, workspaceId: wsId });
          toast.success(t(($) => $.connected_apps.openconnector.toast_connected, { app: name }));
          qc.invalidateQueries({ queryKey: openConnectorKeys.connections() });
          finish();
          return;
        }
        const { redirect_url } = await api.openConnectorConnectInit(slug, { returnTo: target, desktop, scope, workspaceId: wsId });
        openExternal(redirect_url, { webTarget: "same-tab" });
        // Desktop finishes the flow in the system browser and stays here.
        if (desktop) finish();
        return;
      }
      const { redirect_url } = await api.connectApp(scope, slug, target, desktop ? { desktop: true } : undefined);
      openExternal(redirect_url, { webTarget: "same-tab" });
      // Desktop finishes the flow in the system browser and stays here.
      if (desktop) finish();
    } catch (e) {
      refreshFeaturesOnLockedError(qc, wsId, e);
      toast.error(paidFeatureError(e, e instanceof Error && e.message ? e.message : t(($) => $.connected_apps.toast_failed)));
      setPending(false);
    }
  };

  const multiple = availableChannels.length > 1;
  const keyValid = !isKey || apiKey.trim().length > 0;

  return (
    <Dialog open={open} onOpenChange={(next) => !pending && onOpenChange(next)}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ComposioToolkitLogo slug={slug} name={name} fallbackLogo={logo} className="size-5" />
            {t(($) => $.connected_apps.disclosure.title, { app: name })}
          </DialogTitle>
          <DialogDescription>
            {scope === "team"
              ? t(($) => $.connected_apps.disclosure.team_subtitle)
              : t(($) => $.connected_apps.disclosure.personal_subtitle)}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-2 rounded-lg bg-muted/60 p-3">
          <p className="text-body font-medium">{t(($) => $.connected_apps.disclosure.without_asking)}</p>
          <ul className="space-y-1">
            {CLASSES.map((c) => (
              <li key={c} className="flex items-start gap-2 text-body">
                <Check className="mt-0.5 size-3.5 shrink-0 text-success" />
                <span>
                  {t(($) => $.connected_apps.classes[c].label)}
                  <span className="text-muted-foreground"> · {t(($) => $.connected_apps.classes[c].description)}</span>
                </span>
              </li>
            ))}
          </ul>
          <p className="text-caption text-muted-foreground">{t(($) => $.connected_apps.disclosure.logged)}</p>
        </div>

        {multiple && (
          <div className="space-y-2">
            <p className="text-caption font-medium text-muted-foreground">
              {t(($) => $.connected_apps.openconnector.channel_choice_title)}
            </p>
            <div className="grid grid-cols-2 gap-2">
              {availableChannels.map((c) => (
                <button
                  key={c.channel}
                  type="button"
                  disabled={pending}
                  onClick={() => setChannel(c.channel)}
                  aria-pressed={channel === c.channel}
                  className={cn(
                    "rounded-lg border px-3 py-2 text-left text-body outline-none transition-colors",
                    channel === c.channel
                      ? "border-ring bg-surface-hover ring-1 ring-ring"
                      : "border-surface-border hover:bg-surface-hover",
                  )}
                >
                  <span className="block font-medium">
                    {c.channel === "openconnector"
                      ? t(($) => $.connected_apps.openconnector.channel_openconnector)
                      : t(($) => $.connected_apps.openconnector.channel_composio)}
                  </span>
                  <span className="block text-caption text-muted-foreground">
                    {c.connect_method === "key"
                      ? t(($) => $.connected_apps.hub.connect_key)
                      : t(($) => $.connected_apps.hub.connect_oauth)}
                  </span>
                </button>
              ))}
            </div>
            <p className="text-caption text-muted-foreground">
              {t(($) => $.connected_apps.openconnector.channel_choice_description)}
            </p>
          </div>
        )}

        {isKey && (
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-caption font-medium text-muted-foreground" htmlFor={`${slug}-api-key`}>
              <KeyRound className="size-3.5" />
              {t(($) => $.connected_apps.openconnector.key_label)}
            </label>
            <Input
              id={`${slug}-api-key`}
              type="password"
              autoComplete="off"
              value={apiKey}
              disabled={pending}
              onChange={(event) => setApiKey(event.target.value)}
              onKeyDown={(event) => { if (event.key === "Enter" && keyValid && !pending) start(); }}
              placeholder={t(($) => $.connected_apps.openconnector.key_placeholder, { app: name })}
            />
            <p className="text-caption text-muted-foreground">
              {t(($) => $.connected_apps.openconnector.key_hint)}
            </p>
          </div>
        )}

        <ul className="space-y-1.5 text-body">
          <li className="flex items-start gap-2">
            <Bot className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
            <span>
              {agentNames.length > 0
                ? t(($) => $.connected_apps.disclosure.used_by, { agents: agentNames.join(", "), app: name })
                : t(($) => $.connected_apps.disclosure.used_by_none)}
            </span>
          </li>
          <li className="flex items-start gap-2">
            {scope === "team"
              ? <Users className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
              : <Lock className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />}
            <span>
              {scope === "team"
                ? t(($) => $.connected_apps.disclosure.visibility_team)
                : t(($) => $.connected_apps.disclosure.visibility_personal)}
            </span>
          </li>
        </ul>

        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={() => onOpenChange(false)}>
            {t(($) => $.connected_apps.disclosure.cancel)}
          </Button>
          <Button disabled={pending || !keyValid} onClick={start}>
            {pending ? <Loader2 className="animate-spin motion-reduce:animate-none" /> : isKey ? <KeyRound /> : <ArrowUpRight />}
            {isKey
              ? t(($) => $.connected_apps.openconnector.key_continue)
              : t(($) => $.connected_apps.disclosure.continue)}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
