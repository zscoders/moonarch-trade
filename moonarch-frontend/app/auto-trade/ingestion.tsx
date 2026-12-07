"use client";

import { Button, Select, Field, Card, CardHeader } from "../ui/components";

import { useEffect, useRef, useState } from "react";

const labels = {
  solana: "Solana RPC",
  dex: "DEX Screener",
  discovery: "Pool discovery",
  jupiter: "Jupiter quotes",
};
type Source = keyof typeof labels;
type Data = {
  priceUsd?: string;
  pool?: string;
  pairAddress?: string;
  transaction?: { slot: number; signature: string };
  baseToken?: { symbol?: string };
  quoteToken?: { symbol?: string };
  order?: { inAmount: string; outAmount: string };
};
type Observation = {
  kind: string;
  key: string;
  observedAt: string;
  payload: Data;
};
export type SourceState = {
  source: Source;
  status: string;
  count: number;
  lastAttempt: string | null;
  latest: Observation | null;
};
type ReplayEvent = Observation & {
  sequence: string;
  source: Source;
  eventTime: string | null;
};
type Page = {
  through: string;
  next: string;
  more: boolean;
  events: ReplayEvent[];
};
const timestamp = new Intl.DateTimeFormat("en-GB", {
  timeZone: "Asia/Jakarta",
  dateStyle: "short",
  timeStyle: "medium",
});
const stamp = (v: string) => timestamp.format(new Date(v)) + " WIB";
const statuses: Record<string, string> = {
  OK: "Connected",
  STARTING: "Starting",
  STALE: "Overdue",
  BACKFILL: "Catching up",
  HISTORY_GAP: "History gap",
  PARTIAL: "Some sources delayed",
  RATE_LIMITED: "Rate limited",
  ACCESS_DENIED: "Access denied",
  NO_ROUTE: "No route",
  INVALID_RESPONSE: "Invalid response",
  UNAVAILABLE: "Unavailable",
  WRONG_NETWORK: "Wrong network",
  PROVIDER_ERROR: "Provider error",
  RPC_ERROR: "RPC error",
};

function units(value: string, decimals: number) {
  const digits = value.padStart(decimals + 1, "0");
  const fraction = digits.slice(-decimals).replace(/0+$/, "");
  return digits.slice(0, -decimals) + (fraction ? "." + fraction : "");
}

function describe(event: Observation) {
  const p = event.payload;
  if (event.kind === "pool.snapshot") return "SOL / USDC · $" + p.priceUsd;
  if (event.kind === "pool.transaction" && p.transaction)
    return "Finalized slot " + p.transaction.slot.toLocaleString("en-US");
  if (event.kind === "pool.discovered")
    return (
      (p.baseToken?.symbol || "Token") +
      " / " +
      (p.quoteToken?.symbol || "Token")
    );
  if (p.order) {
    const buy = event.kind === "quote.buy";
    return (
      units(p.order.inAmount, buy ? 6 : 9) +
      (buy ? " USDC → " : " SOL → ") +
      units(p.order.outAmount, buy ? 9 : 6) +
      (buy ? " SOL" : " USDC")
    );
  }
  return event.kind;
}

export function Ingestion({
  sources,
  offline,
}: {
  sources?: SourceState[];
  offline: boolean;
}) {
  const [source, setSource] = useState<Source | "">("");
  const [page, setPage] = useState<Page | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  function reset(value: Source | "") {
    active.current?.abort();
    setSource(value);
    setPage(null);
    setError(false);
    setLoading(false);
  }
  async function read(next: boolean) {
    active.current?.abort();
    const ctrl = new AbortController();
    active.current = ctrl;
    setLoading(true);
    setError(false);
    const q = new URLSearchParams({ source, limit: "8" });
    if (next && page) {
      q.set("after", page.next);
      q.set("through", page.through);
    }
    try {
      const res = await fetch("/api/replay?" + q, {
        signal: ctrl.signal,
        cache: "no-store",
      });
      if (!res.ok) throw Error("Replay unavailable");
      const result: Page = await res.json();
      if (!ctrl.signal.aborted) setPage(result);
    } catch {
      if (!ctrl.signal.aborted) setError(true);
    } finally {
      if (!ctrl.signal.aborted) setLoading(false);
    }
  }
  return (
    <Card
      id="market-feeds"
      className="ingestion"
      aria-labelledby="ingestion-heading"
    >
      <CardHeader title="Market feeds" id="ingestion-heading" />
      <div className="sources">
        {(Object.keys(labels) as Source[]).map((name) => {
          const s = sources?.find((item) => item.source === name);
          return (
            <Card as="article" key={name} aria-label={labels[name]}>
              <div className="source-title">
                <h3>{labels[name]}</h3>
                <small>
                  {offline
                    ? "Disconnected"
                    : s
                      ? (statuses[s.status] ?? s.status)
                      : "Loading"}
                </small>
              </div>
              <p>{s?.latest ? describe(s.latest) : "Awaiting first event"}</p>
              <small>
                {s ? s.count.toLocaleString("en-US") + " recorded" : "—"}
                {s?.latest && (
                  <>
                    {" "}
                    ·{" "}
                    <time dateTime={s.latest.observedAt}>
                      {stamp(s.latest.observedAt)}
                    </time>
                  </>
                )}
              </small>
            </Card>
          );
        })}
      </div>
      <div id="journal-replay" className="replay-head">
        <CardHeader title="Event replay" />
        <Field>
          Source{" "}
          <Select
            aria-label="Replay source"
            value={source}
            onChange={(e) => reset(e.target.value as Source | "")}
          >
            <option value="">All sources</option>
            {Object.entries(labels).map(([value, label]) => (
              <option value={value} key={value}>
                {label}
              </option>
            ))}
          </Select>
        </Field>
        <Button disabled={loading} onClick={() => read(false)}>
          {page ? "Restart replay" : "Start replay"}
        </Button>
      </div>
      {loading && <p role="status">Loading recorded events…</p>}
      {error && (
        <p role="alert">
          Could not read the journal. Retry the replay request.
        </p>
      )}
      {page && (
        <div className="replay-results">
          <p>Recorded events through #{page.through}</p>
          {page.events.length === 0 && (
            <p>No recorded events in this selection.</p>
          )}
          {page.events.map((e) => (
            <details key={e.sequence}>
              <summary>
                <span className="mono">#{e.sequence}</span>
                <span>
                  {labels[e.source]} · {describe(e)}
                </span>
                <time dateTime={e.observedAt}>{stamp(e.observedAt)}</time>
              </summary>
              <pre>{JSON.stringify(e, null, 2)}</pre>
            </details>
          ))}
          {page.more && (
            <Button disabled={loading} onClick={() => read(true)}>
              Next events
            </Button>
          )}
          {!page.more && page.events.length > 0 && (
            <small>End of this replay</small>
          )}
        </div>
      )}
    </Card>
  );
}
