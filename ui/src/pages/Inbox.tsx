import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Inbox, Loader2, MessageSquareText, RefreshCw } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import { api, type InboxQuery } from "../api/client";
import { Empty, ErrorNote, PageHeader, Pill } from "../components/common";
import { PAGE_SIZE, Pager, useCursorPages } from "../components/Pager";
import { formatDateTime, shortId, simNumber } from "../lib/format";
import { cn } from "../lib/utils";

export function InboxPage() {
  const [params, setParams] = useSearchParams();
  const deviceId = params.get("deviceId") ?? "";
  const sender = params.get("sender") ?? "";
  const setFilter = (key: string, value: string) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    setParams(next, { replace: true });
  };

  const devices = useQuery({ queryKey: ["devices"], queryFn: api.listDevices });
  const deviceLabel = (id?: string) => {
    if (!id) return "—";
    const d = devices.data?.devices.find((x) => x.deviceId === id);
    return d?.label || shortId(id);
  };
  const forwarding = devices.data?.devices.filter((d) => d.policy.inbound?.enabled) ?? [];

  const filter: InboxQuery = { deviceId: deviceId || undefined, sender: sender || undefined, limit: PAGE_SIZE };
  // Refreshed by the live stream on every sms.received.
  const pages = useCursorPages(JSON.stringify(filter));
  const inbox = useQuery({
    queryKey: ["inbox", filter, pages.cursor],
    queryFn: () => api.listInbox({ ...filter, cursor: pages.cursor }),
    // The page being left stays in view until the next one is there.
    placeholderData: keepPreviousData,
  });
  const rows = inbox.data?.messages ?? [];

  return (
    <>
      <PageHeader
        title="SMS reçus"
        subtitle="Les messages que vos téléphones reçoivent et que leurs règles transmettent (ex. confirmations Orange Money)."
        actions={
          <button className="btn-secondary" onClick={() => inbox.refetch()} disabled={inbox.isFetching}>
            <RefreshCw className={inbox.isFetching ? "size-4 animate-spin" : "size-4"} aria-hidden />
            Actualiser
          </button>
        }
      />

      {devices.isSuccess && forwarding.length === 0 && (
        <div className="card mb-4 p-4 text-sm text-muted-foreground">
          Aucun téléphone ne transmet ses SMS reçus. Activez-le dans <span className="font-medium text-foreground">Appareils → Règles → SMS reçus</span>,
          en limitant de préférence aux expéditeurs utiles (OrangeMoney, MoovMoney…) : le reste ne quitte jamais le téléphone.
        </div>
      )}

      <div className="card mb-4 grid gap-3 p-4 sm:grid-cols-2">
        <select className="input" value={deviceId} onChange={(e) => setFilter("deviceId", e.target.value)} aria-label="Appareil">
          <option value="">Tous les appareils</option>
          {devices.data?.devices.map((d) => (
            <option key={d.deviceId} value={d.deviceId}>
              {d.label || shortId(d.deviceId)}
            </option>
          ))}
        </select>
        <input
          className="input"
          placeholder="Expéditeur exact (OrangeMoney)"
          value={sender}
          onChange={(e) => setFilter("sender", e.target.value.trim())}
          aria-label="Expéditeur"
        />
      </div>

      <ErrorNote error={inbox.error} className="mb-4" />

      <div className={cn("card overflow-hidden", inbox.error && !inbox.data && "hidden")}>
        {/* A phone gets a list: the sender and the time, then the message. */}
        <ul className="divide-y md:hidden">
          {rows.map((m) => (
            <li key={m.messageId} className="flex flex-col gap-1 px-4 py-3">
              <span className="flex items-baseline gap-2">
                <span className="min-w-0 flex-1 truncate text-sm font-medium">{m.sender}</span>
                <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{formatDateTime(m.receivedAt)}</span>
              </span>
              <span className="text-sm whitespace-pre-wrap">{m.body}</span>
              {m.fields && (
                <span className="flex flex-wrap gap-1">
                  {Object.entries(m.fields).map(([k, v]) => (
                    <span key={k} className="rounded-sm bg-muted px-1.5 py-0.5 font-mono text-xs">
                      {k}: {v}
                    </span>
                  ))}
                </span>
              )}
              <span className="text-xs text-muted-foreground">{deviceLabel(m.deviceId)}</span>
            </li>
          ))}
        </ul>
        <div className={cn("hidden overflow-x-auto", rows.length > 0 && "md:block")}>
          <table className="w-full">
            <thead className="border-b bg-muted/50">
              <tr>
                <th className="th">Reçu</th>
                <th className="th">Expéditeur</th>
                <th className="th">Message</th>
                <th className="th">Appareil</th>
                <th className="th">Webhook</th>
              </tr>
            </thead>
            <tbody className="divide-y">
              {rows.map((m) => (
                <tr key={m.messageId} className="align-top">
                  <td className="td whitespace-nowrap text-muted-foreground">{formatDateTime(m.receivedAt)}</td>
                  <td className="td whitespace-nowrap font-medium">{m.sender}</td>
                  <td className="td max-w-xl text-sm">
                    <div className="whitespace-pre-wrap">{m.body}</div>
                    {m.fields && (
                      <div className="mt-1 flex flex-wrap gap-1">
                        {Object.entries(m.fields).map(([k, v]) => (
                          <span key={k} className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">
                            {k}: {v}
                          </span>
                        ))}
                      </div>
                    )}
                  </td>
                  <td className="td whitespace-nowrap text-muted-foreground">
                    {deviceLabel(m.deviceId)}
                    {m.subscriptionId !== undefined && <span className="text-xs"> · {simNumber(devices.data?.devices, m.deviceId, m.subscriptionId)}</span>}
                  </td>
                  <td className="td whitespace-nowrap">
                    {!m.webhook ? (
                      <span className="text-xs text-muted-foreground">—</span>
                    ) : m.webhook.delivered ? (
                      <Pill tone="success">Livré</Pill>
                    ) : m.webhook.lastError ? (
                      <span title={m.webhook.lastError}>
                        <Pill tone="warning">{m.webhook.attempts} essai{m.webhook.attempts > 1 ? "s" : ""}</Pill>
                      </span>
                    ) : (
                      <Pill tone="info">En cours</Pill>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {inbox.isSuccess && rows.length === 0 && (
          <Empty icon={sender || deviceId ? <Inbox /> : <MessageSquareText />}>
            {sender || deviceId ? "Aucun message ne correspond aux filtres." : "Aucun SMS reçu pour l'instant."}
          </Empty>
        )}
        {inbox.isLoading && <Empty icon={<Loader2 className="animate-spin" />}>Chargement…</Empty>}
        <Pager
          page={pages.page}
          count={rows.length}
          hasNext={!!inbox.data?.nextCursor}
          prev={pages.prev}
          next={() => pages.next(inbox.data?.nextCursor)}
          busy={inbox.isPlaceholderData}
        />
      </div>

    </>
  );
}
