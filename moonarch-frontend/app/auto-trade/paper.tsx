"use client";

import type { ScannerReading } from "./screener";
import { Button, Card, CardHeader, Badge, Empty } from "../ui/components";
import { useEffect, useState, useRef } from "react";
import {
  appendObservation,
  type PricePoint,
  type MarketFeed,
} from "./market-data";

export const paperStrategies = [
  "AR-S1/micro-1",
  "AR-S2/micro-candidate-1",
] as const;
export type PaperStrategy = (typeof paperStrategies)[number];
export const strategyName = (policy: string) => policy.split("/")[0];

export type Position = {
  policy?: PaperStrategy;
  researchRun?: string | null;
  id: string;
  screen: string;
  mint: string;
  symbol: string;
  state: string;
  quantity: string;
  openedAt: string;
  closedAt: string | null;
  reason: string;
  issue: string;
  value: string | null;
  valuedAt: string | null;
  realized: string | null;
  version: string;
  buyQuote: string;
  sellQuote: string | null;
  entryNotional?: string;
  exitProfile?: string;
};
type Posting = {
  id: string;
  position: string;
  side: string;
  cash: string;
  reserve: string;
  feeBuffer: string;
  fee: string;
  quantity: string;
  net: string;
};
export type Desk = {
  strategy?: PaperStrategy;
  sessionId: string;
  mode: string;
  state: string;
  version: string;
  sequence: string;
  asOf: string;
  cash: string | null;
  reserve: string | null;
  feeReserve: string | null;
  exposure: string | null;
  equity: string | null;
  realized: string | null;
  fees: string | null;
  growth?: {
    modelSupport?: { hasModel: boolean; eligible: number; hasBounds: boolean };
    settledEquity: string;
    nextEntry: string;
    profitTargetMin: string;
    profitTargetMax: string;
    milestone: string;
    slotsUsed: number;
    slotsLimit: number;
    positionsAtTarget: number;
    positionsAboveTarget: number;
    closedPositions: number;
  } | null;
  Active: number;
  Closed: number;
  rows: Position[];
  recent: Position[];
  ledger: Posting[];
  history: { at: string; price: string | null }[];
  decisions: {
    screen: string;
    policy: PaperStrategy;
    action: string;
    score: number;
    reason: string;
  }[];
  localDecisions: number;
  budget: {
    cloudEnabled: boolean;
    dailyUsd: string;
    monthlyUsd: string;
    requests: number;
    spentUsd: string;
  };
  heartbeat: string | null;
  recoveredAt: string | null;
  auditAt: string | null;
  fault: string;
};
export const amount = (s: string | null | undefined) =>
  s == null
    ? "—"
    : (Number(s) / 1e6).toLocaleString("en-US", {
        minimumFractionDigits: 2,
        maximumFractionDigits: 6,
      });

export function portfolioValuationAt(positions: Position[], now: number) {
  let latest: string | null = null;
  for (const position of positions) {
    if (position.state === "BUY_PENDING") continue;
    if (position.value == null || !position.valuedAt) return null;
    const at = Date.parse(position.valuedAt);
    if (!Number.isFinite(at) || now - at > 2000) return null;
    if (latest === null || at > Date.parse(latest)) latest = position.valuedAt;
  }
  return latest;
}
export function useDesk(
  id: string | undefined,
  mode: string,
  includeMarket: boolean,
  includeScanner = false,
) {
  const [scanner, setScanner] = useState<ScannerReading | null>(null);
  const [market, setMarket] = useState<MarketFeed | null>(null);
  const [desk, set] = useState<Desk | null>(null);
  const [connection, state] = useState("Connecting");
  const [notice, message] = useState("");
  const [busy, lock] = useState(false);
  const current = useRef("");
  const request = useRef({ intent: "", key: "" });
  useEffect(() => {
    if (!id) return;
    const session = id;
    let active = true,
      latestSequence = BigInt(-1),
      latestAt = 0;
    current.current = id;
    const abort = new AbortController();
    const params = new URLSearchParams({ mode, sessionId: id });
    if (includeScanner) params.set("scanner", "1");
    if (includeMarket) params.set("market", "1");
    let valuations: PricePoint[] = [];
    let observations: PricePoint[] = [];
    let lastFrame = 0;
    function accept(p: Desk) {
      const seq = BigInt(p.sequence),
        at = Date.parse(p.asOf);
      if (
        active &&
        p.sessionId === session &&
        p.mode === mode &&
        (seq > latestSequence || (seq === latestSequence && at >= latestAt))
      ) {
        latestSequence = seq;
        latestAt = at;
        if (includeMarket && p.rows.some((position) => position.state !== "BUY_PENDING")) {
          const valuedAt = portfolioValuationAt(p.rows, at);
          if (p.equity != null && valuedAt) {
            valuations = appendObservation(
              valuations,
              valuedAt,
              String(Number(p.equity) / 1e6),
            );
          } else if (valuations.at(-1)?.price !== null) {
            valuations = appendObservation(valuations, p.asOf, null);
          }
        }
        set(
          valuations.length
            ? { ...p, history: [...p.history, ...valuations] }
            : p,
        );
      }
    }
    let stream: EventSource;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let streaming = false;
    function connect() {
      if (!active) return;
      stream = new EventSource("/api/paper/stream?" + params);
      stream.onmessage = (e) => {
        if (!active) return;
        try {
          const frame = JSON.parse(e.data);
          if (
            frame.payload?.sessionId !== session ||
            frame.payload.mode !== mode
          )
            return;
          accept(frame.payload);
          if (includeScanner && frame.scanner) setScanner({ data: frame.scanner, receivedAt: Date.now() });
          if (includeMarket && frame.market?.lastAttempt) {
            const feed: MarketFeed = frame.market;
            if (feed.snapshot) {
              observations = appendObservation(
                observations,
                feed.snapshot.observedAt,
                feed.snapshot.priceUsd,
              );
            }
            setMarket({ ...feed, history: observations });
          }
          lastFrame = Date.now();
          streaming = true;
          state("Streaming");
        } catch {
          reconnect();
        }
      };
      stream.onerror = reconnect;
    }
    function reconnect() {
      stream.close();
      streaming = false;
      if (!active) return;
      state("Reconnecting");
      clearTimeout(retry);
      // An HTTP error during API restart can close EventSource permanently.
      retry = setTimeout(connect, 3000);
    }
    connect();
    async function snapshot() {
      if (streaming) {
        if (Date.now() - lastFrame < 8000) return;
        reconnect();
      }
      try {
        const r = await fetch("/api/paper?" + params, {
          cache: "no-store",
          signal: abort.signal,
        });
        if (r.ok) accept(await r.json());
      } catch {
        if (active) state("Reconnecting");
      }
    }
    void snapshot();
    const timer = setInterval(snapshot, 4000);
    return () => {
      active = false;
      current.current = "";
      clearInterval(timer);
      clearTimeout(retry);
      stream.close();
      abort.abort();
    };
  }, [id, mode, includeMarket, includeScanner]);
  const data = desk?.sessionId === id && desk?.mode === mode ? desk : null;
  async function command(
    action: string,
    pos?: Position,
    strategy?: PaperStrategy,
  ) {
    if (!data || mode !== "PAPER" || busy) return;
    const version = pos?.version ?? data.version;
    const intent = [id, action, version, pos?.id, strategy].join("/");
    if (request.current.intent !== intent)
      request.current = { intent, key: crypto.randomUUID() };
    lock(true);
    message("");
    try {
      const r = await fetch("/api/paper", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          mode,
          sessionId: id,
          requestId: request.current.key,
          action,
          strategy,
          position: pos?.id,
          version,
        }),
      });
      if (!r.ok)
        throw Error(
          r.status === 409
            ? "State changed or engine not ready. Review the latest snapshot."
            : "Command unavailable. Retry.",
        );
      if (current.current === id) {
        message(
          strategy
            ? `Paper strategy set to ${strategyName(strategy)}.`
            : "Paper command accepted.",
        );
        request.current = { intent: "", key: "" };
      }
    } catch (e) {
      if (current.current === id)
        message(e instanceof Error ? e.message : "Command unavailable.");
    } finally {
      if (current.current === id) lock(false);
    }
  }
  return { data, market, scanner, connection, command, notice, busy };
}
export function Trades({
  clock,
  desk,
  closed,
  screeningCounts,
  command,
}: {
  clock: number;
  desk: Desk | null;
  closed: boolean;
  screeningCounts?: { candidates: number; rejected: number; scanning: number };
  command: (action: string, p: Position) => void;
}) {
  const [older, setOlder] = useState<{
    rows: Position[];
    next: string;
    through: string;
    more: boolean;
  } | null>(null);
  const [error, setError] = useState(false);
  const [loading, setLoading] = useState(false);
  const [inspected, inspect] = useState<string | null>(null);
  const rows = closed ? (older?.rows ?? desk?.recent) : desk?.rows;
  async function next() {
    if (!desk || !rows?.length) return;
    setLoading(true);
    setError(false);
    try {
      const p = new URLSearchParams({
        sessionId: desk.sessionId,
        mode: desk.mode,
        stage: "CLOSED",
        after: rows[rows.length - 1].id,
        through: older?.through ?? desk.sequence,
      });
      const r = await fetch("/api/paper?" + p);
      if (!r.ok) throw Error();
      setOlder(await r.json());
    } catch {
      setError(true);
    } finally {
      setLoading(false);
    }
  }
  if (!rows) return <Empty>Loading session positions…</Empty>;
  const now = clock;
  const columns = closed
    ? ["Token", "Exit reason", "Net realized P&L", "State", "Detail"]
    : [
        "Token / strategy",
        "Entry value",
        "Exit value",
        "Net P&L",
        "TP / SL",
        "Hold",
        "State",
        "Detail",
      ];
  const selected = rows.find((p) => p.id === inspected);
  let emptyMessage = "No active trades in this session.";
  if (closed) {
    emptyMessage = "No reconciled exits in this session.";
  } else if (desk?.mode === "SHADOW") {
    emptyMessage = "Live Market observes prices and screening decisions. Switch to Paper for simulated trades.";
  } else if (desk?.state === "RUNNING" && screeningCounts?.candidates === 0) {
    const { rejected, scanning } = screeningCounts;
    emptyMessage = rejected
      ? `Waiting for a pool to pass AR-Shield. Open Rejected to inspect the checks for ${rejected} screened ${rejected === 1 ? "pool" : "pools"}.`
      : "Waiting for the first pool to pass AR-Shield.";
    if (scanning) emptyMessage += ` Awaiting screening: ${scanning}.`;
  }
  function values(p: Position) {
    const fresh =
      p.value != null &&
      p.valuedAt != null &&
      now - Date.parse(p.valuedAt) <= 2000;
    const proceeds = fresh && p.value ? BigInt(p.value) - BigInt(1000) : null;
    const net = closed
      ? p.realized == null
        ? null
        : BigInt(p.realized)
      : proceeds === null
        ? null
        : proceeds - BigInt(p.entryNotional ?? "1000000") - BigInt(1000);
    return { fresh, proceeds, net };
  }
  function signed(v: bigint | null) {
    return v === null ? "—" : (v > 0 ? "+" : "") + amount(v.toString());
  }
  return (
    <div>
      <div className="tablewrap">
        <table className="lifecycle-table">
          <thead>
            <tr>
              {columns.map((col) => (
                <th key={col}>{col.toUpperCase()}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => {
              const { proceeds, net } = values(p);
              const elapsed = Math.max(
                0,
                Math.floor((now - Date.parse(p.openedAt)) / 1000),
              );
              const age =
                Math.floor(elapsed / 60) +
                ":" +
                String(elapsed % 60).padStart(2, "0");
              return (
                <tr key={p.id}>
                  <td className="token-cell">
                    <span className="coin">{p.symbol?.[0] || "·"}</span>
                    {p.symbol || p.mint.slice(0, 8)}
                    <div className="tiny">
                      {strategyName(p.policy ?? paperStrategies[0])} · Solana
                    </div>
                  </td>
                  {closed ? (
                    <td>{p.reason.replaceAll("_", " ")}</td>
                  ) : (
                    <>
                      <td>
                        {amount(p.entryNotional ?? "1000000")} USDC
                      </td>
                      <td>{amount(proceeds?.toString())}</td>
                    </>
                  )}
                  <td className={net === null ? "" : net < 0 ? "red" : "green"}>
                    {signed(net)}
                  </td>
                  {!closed && (
                    <>
                      <td>{p.exitProfile === "paper-growth/1" ? "$5–$10 net / −2%" : "+3% / −2%"}</td>
                      <td>{age}</td>
                    </>
                  )}
                  <td>
                    <Badge
                      tone={
                        p.state === "STRANDED"
                          ? "bad"
                          : p.state.endsWith("PENDING")
                            ? "warn"
                            : "good"
                      }
                    >
                      {p.state}
                    </Badge>
                  </td>
                  <td>
                    <Button
                      variant="quiet"
                      aria-expanded={p.id === inspected}
                      aria-label={"Inspect position " + p.id}
                      onClick={() => inspect(p.id === inspected ? null : p.id)}
                    >
                      {p.id === inspected ? "Hide" : "Inspect"}
                    </Button>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {!rows.length && <Empty>{emptyMessage}</Empty>}
      {selected && (
        <div className="trade-detail paper-position">
          <dl className="kv">
            <dt>Position / screen</dt>
            <dd>
              #{selected.id} · {selected.policy ?? paperStrategies[0]} · #
              {selected.screen}
            </dd>
            <dt>Mint</dt>
            <dd>{selected.mint}</dd>
            <dt>Simulated quantity</dt>
            <dd>{selected.quantity} raw units</dd>
            <dt>Entry / modeled fee per fill</dt>
            <dd>{amount(selected.entryNotional ?? "1000000")} USDC / 0.001 USDC</dd>
            <dt>Exit profile</dt>
            <dd>{selected.exitProfile ?? "micro/1"}</dd>
            <dt>TP / SL / hold limit</dt>
            <dd>{selected.exitProfile === "paper-growth/1" ? "$5–$10 net / −2% / 90 min" : "+3% / −2% / 180 s"}</dd>
            {selected.exitProfile === "paper-growth/1" && <>
              <dt>Momentum exit</dt>
              <dd>At $5 net, fresh momentum can extend the hold. The exit threshold follows 80% of peak net profit with a $5 floor, up to the $10 target.</dd>
            </>}
            <dt>Opened</dt>
            <dd>{new Date(selected.openedAt).toLocaleString()}</dd>
            {selected.closedAt && (
              <>
                <dt>Closed</dt>
                <dd>{new Date(selected.closedAt).toLocaleString()}</dd>
              </>
            )}
            <dt>Exit reason</dt>
            <dd>{selected.reason || "Monitoring"}</dd>
            <dt>Quote status</dt>
            <dd>
              {selected.issue ||
                (closed
                  ? "Reconciled"
                  : values(selected).fresh
                    ? "Fresh"
                    : "Awaiting fresh quote")}
            </dd>
            <dt>Last valuation</dt>
            <dd>
              {selected.valuedAt
                ? new Date(selected.valuedAt).toLocaleTimeString()
                : "—"}
            </dd>
            <dt>Buy / sell quote IDs</dt>
            <dd>
              {selected.buyQuote} / {selected.sellQuote ?? "—"}
            </dd>
            {closed && (
              <>
                <dt>Gross exit proceeds</dt>
                <dd>{amount(selected.value)} USDC</dd>
                <dt>Reconciled residual</dt>
                <dd>0 raw units</dd>
              </>
            )}
          </dl>
          {!closed &&
            !selected.reason &&
            ["OPEN", "STRANDED"].includes(selected.state) && (
              <Button onClick={() => command("exit", selected)}>
                Full paper exit
              </Button>
            )}
        </div>
      )}
      {closed && (older ? older.more : (desk?.Closed ?? 0) > rows.length) && (
        <Button disabled={loading} onClick={next}>
          Older exits
        </Button>
      )}
      {older && <Button onClick={() => setOlder(null)}>Latest exits</Button>}
      {error && <p role="alert">Could not read older exits.</p>}
    </div>
  );
}
export function EngineHealth({
  clock,
  desk,
  connection,
}: {
  clock: number;
  desk: Desk | null;
  connection: string;
}) {
  return (
    <Card id="engine-health">
      <CardHeader title="Engine health" />
      <dl className="kv">
        <dt>Portfolio stream</dt>
        <dd>{connection}</dd>
        <dt>Exit worker</dt>
        <dd>
          {!desk?.heartbeat
            ? desk?.mode === "SHADOW"
              ? "Observation only"
              : "Awaiting heartbeat"
            : clock - Date.parse(desk.heartbeat) > 12000
              ? "Overdue"
              : "Healthy"}
        </dd>
        <dt>Recovery completed</dt>
        <dd>
          {desk?.recoveredAt
            ? new Date(desk.recoveredAt).toLocaleTimeString()
            : "—"}
        </dd>
        <dt>Ledger audit</dt>
        <dd>{desk?.fault || (desk?.auditAt ? "Reconciled" : "—")}</dd>
      </dl>
    </Card>
  );
}

export function AiUsage({ desk }: { desk: Desk | null }) {
  return (
    <Card id="ai-usage">
      <CardHeader title="AI usage &amp; cost" />
      <dl className="kv">
        <dt>Cloud inference</dt>
        <dd>
          {desk?.budget
            ? desk.budget.cloudEnabled
              ? "Enabled"
              : "Disabled"
            : "—"}
        </dd>
        <dt>Cloud requests / spend</dt>
        <dd>
          {desk?.budget
            ? `${desk.budget.requests} / $${desk.budget.spentUsd}`
            : "—"}
        </dd>
        <dt>Daily / monthly budget</dt>
        <dd>
          {desk?.budget
            ? `$${desk.budget.dailyUsd} / $${desk.budget.monthlyUsd}`
            : "—"}
        </dd>
        <dt>Local Paper decisions</dt>
        <dd>{desk?.localDecisions ?? "—"}</dd>
      </dl>
    </Card>
  );
}

export function PaperLedger({ desk }: { desk: Desk | null }) {
  if (desk?.mode !== "PAPER") return null;
  return (
    <Card className="stack" id="paper-ledger">
      <CardHeader title="Paper ledger" />
      {desk.ledger.length ? (
        <div className="tablewrap">
          <table>
            <thead>
              <tr>
                {[
                  "Posting",
                  "Position",
                  "Fill",
                  "Cash Δ",
                  "Reserve Δ",
                  "Fee buffer Δ",
                  "Fee",
                  "Token units Δ",
                ].map((t) => (
                  <th key={t}>{t}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {desk.ledger.map((l) => (
                <tr key={l.id}>
                  <td>#{l.id}</td>
                  <td>#{l.position}</td>
                  <td>{l.side}</td>
                  <td>{amount(l.cash)}</td>
                  <td>{amount(l.reserve)}</td>
                  <td>{amount(l.feeBuffer)}</td>
                  <td>{amount(l.fee)}</td>
                  <td>{l.quantity}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <Empty>Awaiting the first paper fill.</Empty>
      )}
    </Card>
  );
}
