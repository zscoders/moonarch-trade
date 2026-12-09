"use client";

import {
  Button,
  Choice,
  Card,
  CardHeader,
  Badge,
  Note,
  Empty,
} from "../ui/components";

import { stages, type Stage } from "../navigation";
import { CopyContract } from "../ui/copy-contract";
import { Skeleton } from "../ui/skeleton";
import { decimal } from "../ui/numbers";
import {
  Trades,
  type Desk,
  type Position,
  amount,
  strategyName,
} from "./paper";
import { useEffect, useState } from "react";

type Gate = {
  group: string;
  status: "PASS" | "RISK" | "UNKNOWN";
  code: string;
  reason: string;
};
type Report = {
  mint: string;
  pool: string;
  symbol: string;
  dex: string;
  sequence: string;
  snapshot: string;
  ruleVersion: string;
  asOf: string;
  verdict: "BLOCK" | "PASS";
  gates: Gate[];
  features: Record<string, number>;
};
type Pending = {
  sequence: string;
  observedAt: string;
  pair: {
    pairAddress: string;
    baseToken: { symbol: string; address: string };
    dexId: string;
  };
};
type Page = {
  through: string;
  discoveryThrough: string;
  next: string;
  more: boolean;
  tokens: Report[];
  pending?: Pending[];
  recent?: Report[];
  counts: { scanning: number; candidates: number; rejected: number };
};
type Query = { after?: string; through?: string; discoveryThrough?: string };
const labels = {
  PASS: "Passed",
  RISK: "Risk",
  UNKNOWN: "Unverified",
  BLOCK: "Blocked",
};
const metrics: Record<string, string> = {
  netVolumeFlow1h: "Net volume flow · 1h",
  countImbalance5m: "Trade count imbalance · 5m",
  organicVolumePct1h: "Organic volume · 1h (%)",
  organicBuyPct1h: "Organic buy volume · 1h (%)",
  liquidityChangePct: "Liquidity change since discovery (%)",
  baseReserveChangePct: "Base reserve change (%)",
  quoteReserveChangePct: "Quote reserve change (%)",
  ownerHhiObserved: "Observed owner HHI",
  clusterHhiObserved: "Observed cluster HHI",
  controlClusters: "Control clusters",
  top10ObservedPct: "Top ten concentration (%)",
  creatorObservedPct: "Creator cluster (%)",
  walletOwners: "Observed owners",
  holderCoveragePct: "Adjusted holder coverage (%)",
  maxImpactBps: "Peak quote impact (bps)",
  roundTripCostBps: "Quoted round-trip cost (bps)",
  redeemableLpPct: "Redeemable LP supply (%)",
  whirlpoolFundedPositionsSampled: "Funded Whirlpool positions sampled",
  whirlpoolPermanentLocksSampled: "Verified permanent locks in sample",
};
const date = new Intl.DateTimeFormat("en-GB", {
  dateStyle: "short",
  timeStyle: "medium",
  timeZone: "Asia/Jakarta",
});
const format = (v: string) => date.format(new Date(v)) + " WIB";

function Decision({ r }: { r: Report }) {
  const [replayStatus, setReplayStatus] = useState("");
  async function replay() {
    setReplayStatus("Replaying…");
    try {
      const res = await fetch("/api/tokens?" + evidence, {
        cache: "no-store",
        signal: AbortSignal.timeout(5000),
      });
      if (!res.ok) throw Error("Replay unavailable");
      const data = await res.json();
      if (data.report?.snapshot !== r.snapshot)
        throw Error("Snapshot mismatch");
      const outcomes: Record<string, string> = {
        VERIFIED: "Replay matches the recorded decision.",
        ARCHIVED_RULE: "This snapshot uses an archived rule version.",
        MISMATCH: "Replay differs from the recorded decision.",
      };
      setReplayStatus(outcomes[data.replay] ?? "Replay unavailable.");
    } catch {
      setReplayStatus("Replay unavailable. Retry this decision.");
    }
  }
  const evidence = new URLSearchParams({ mint: r.mint, snapshot: r.snapshot });
  const discoveryQuery = new URLSearchParams({
    source: "discovery",
    after: (BigInt(r.sequence) - BigInt(1)).toString(),
    through: r.sequence,
    limit: "1",
  });
  return (
    <div className="decision-body">
      <p className="screen-address">
        <b>Mint</b> {r.mint}
        <br />
        <b>Pool</b> {r.pool}
      </p>
      <ul className="checks">
        {r.gates.map((g, i) => (
          <li key={g.code + i}>
            <span className={"verdict " + g.status}>{labels[g.status]}</span>
            <div>
              <strong>{g.group}</strong>
              <span className="reason-code">{g.code}</span>
              <p>{g.reason}</p>
            </div>
          </li>
        ))}
      </ul>
      {Object.keys(r.features).length > 0 && (
        <dl className="screen-features">
          {Object.entries(r.features).map(([name, value]) => (
            <div key={name}>
              <dt>{metrics[name] ?? name}</dt>
              <dd>
                {decimal.format(value)}
              </dd>
            </div>
          ))}
        </dl>
      )}
      <div className="provenance">
        <span>
          Recorded <time dateTime={r.asOf}>{format(r.asOf)}</time> ·{" "}
          {r.ruleVersion}
        </span>
        <a
          href={"/api/replay?" + discoveryQuery}
          target="_blank"
          rel="noreferrer"
        >
          Discovery #{r.sequence} ↗
        </a>
        <a href={"/api/tokens?" + evidence} target="_blank" rel="noreferrer">
          Snapshot #{r.snapshot} evidence ↗
        </a>
        <Button onClick={replay} disabled={replayStatus === "Replaying…"}>
          Replay decision
        </Button>
        {replayStatus && <span role="status">{replayStatus}</span>}
      </div>
    </div>
  );
}

const verdictFor = {
  candidates: "PASS",
  rejected: "BLOCK",
  scanning: "PENDING",
  active: "",
  closed: "",
};
function reason(r: Report) {
  return (
    (
      r.gates.find((g) => g.status === "RISK") ??
      r.gates.find((g) => g.status === "UNKNOWN")
    )?.reason ?? "Every required check passed."
  );
}
export function Security({
  view,
  stage,
  select,
  desk,
  deskPending,
  command,
}: {
  view: "all" | "lifecycle" | "decisions";
  stage: Stage;
  select: (s: Stage) => void;
  desk: Desk | null;
  deskPending: boolean;
  command: (action: string, p: Position) => void;
}) {
  const [query, setQuery] = useState<Query>({});
  const [result, setResult] = useState<{ query: Query; page: Page } | null>(
    null,
  );
  const [failure, setFailure] = useState<Query | null>(null);
  const [open, setOpen] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const params = new URLSearchParams({
      limit: "6",
      verdict: verdictFor[stage],
      ...query,
    });
    async function read() {
      try {
        const res = await fetch("/api/tokens?" + params, {
          signal: controller.signal,
          cache: "no-store",
        });
        if (!res.ok) throw Error("Screen unavailable");
        const page: Page = await res.json();
        if (!controller.signal.aborted) {
          setResult({ query, page });
          setFailure(null);
        }
      } catch {
        if (!controller.signal.aborted) setFailure(query);
      } finally {
        if (!controller.signal.aborted && !query.through && !open)
          timer = setTimeout(read, 15000);
      }
    }
    if (!open) void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [open, query, stage]);
  const page = result?.query === query ? result.page : null;
  const summary = page?.counts;
  const inspected = page?.tokens.find((r) => r.snapshot === open);
  const isTrade = stage === "active" || stage === "closed";
  const refresh = () => {
    setOpen("");
    setQuery({});
  };
  function rowDetail(r: Report) {
    return (
      <div className="trade-detail screening">
        <Decision r={r} />
      </div>
    );
  }
  return (
    <>
      {view !== "decisions" && (
        <Card
          className="stack"
          id="lifecycle"
          aria-labelledby="lifecycle-title"
        >
          <CardHeader title="Token lifecycle" id="lifecycle-title">
            <Button onClick={refresh}>Refresh decisions</Button>
          </CardHeader>
          <div
            className="tabs life-tabs"
            role="group"
            aria-label="Token lifecycle filters"
          >
            {stages.map(([id, label]) => (
              <Choice
                key={id}

                selected={stage === id}
                onClick={() => select(id)}
              >
                {label}
                <span className="count">
                  {id === "active" || id === "closed"
                    ? ((id === "active" ? desk?.Active : desk?.Closed) ?? "—")
                    : (summary?.[id] ?? "—")}
                </span>
              </Choice>
            ))}
          </div>
          {isTrade && deskPending ? <Skeleton variant="table" label="Loading session positions" /> : isTrade ? (
            <Trades
              desk={desk}
              closed={stage === "closed"}
              screeningCounts={failure === query ? undefined : summary}
              command={command}
            />
          ) : failure === query ? (
            <Empty role="alert">
              Screening data is unavailable. Refresh decisions to retry.
            </Empty>
          ) : !page ? (
            <Skeleton variant="table" label="Loading recorded decisions" />
          ) : stage === "scanning" ? (
            <>
              {(page.pending ?? []).length > 0 ? (
                <div className="tablewrap">
                  <table className="activity-table">
                    <thead>
                      <tr>
                        <th>TOKEN</th>
                        <th>POOL</th>
                        <th>OBSERVED</th>
                        <th>STATUS</th>
                      </tr>
                    </thead>
                    <tbody>
                      {page.pending?.map((c) => (
                        <tr key={c.sequence}>
                          <td>
                            <span className="coin">
                              {c.pair.baseToken.symbol?.[0]}
                            </span>
                            {c.pair.baseToken.symbol}
                            <div><CopyContract mint={c.pair.baseToken.address} symbol={c.pair.baseToken.symbol} /></div>
                          </td>
                          <td>{c.pair.dexId}</td>
                          <td>{format(c.observedAt)}</td>
                          <td>
                            <Badge tone="warn">Awaiting screening</Badge>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                <Empty>
                  All recorded discoveries have a screening decision.
                </Empty>
              )}
            </>
          ) : (
            <>
              {page.tokens.length === 0 ? (
                <Empty>
                  No recorded{" "}
                  {stage === "candidates" ? "candidates" : "rejections"} in this
                  snapshot.
                </Empty>
              ) : (
                <div className="tablewrap">
                  <table className="activity-table lifecycle-table">
                    <thead>
                      <tr>
                        <th>TOKEN / POOL</th>
                        <th>REASON</th>
                        <th>STATUS</th>
                        <th>DETAIL</th>
                      </tr>
                    </thead>
                    <tbody>
                      {page.tokens.map((r) => (
                        <tr key={r.snapshot}>
                          <td className="token-cell">
                            <span className="coin">{r.symbol?.[0] || "·"}</span>
                            {r.symbol || r.mint.slice(0, 8)}
                            <div className="tiny">{r.dex}</div>
                            <CopyContract mint={r.mint} symbol={r.symbol} />
                          </td>
                          <td className="reason">{reason(r)}</td>
                          <td>
                            <Badge tone={r.verdict === "PASS" ? "good" : "bad"}>
                              {labels[r.verdict]}
                            </Badge>
                          </td>
                          <td>
                            <Button
                              variant="quiet"
                              aria-label={"Inspect " + (r.symbol || r.mint)}
                              aria-expanded={open === r.snapshot}
                              onClick={() =>
                                setOpen(open === r.snapshot ? "" : r.snapshot)
                              }
                            >
                              {open === r.snapshot ? "Hide" : "Inspect"}
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {inspected && rowDetail(inspected)}
            </>
          )}
          {page && !isTrade && page.more && (
            <Button
              className="next-page"
              onClick={() => {
                setOpen("");
                setQuery({
                  after: page.next,
                  through: page.through,
                  discoveryThrough: page.discoveryThrough,
                });
              }}
            >
              Next decisions
            </Button>
          )}
        </Card>
      )}
      {view !== "lifecycle" && (
        <div className="grid gtrade stack">
          <Card id="decisions">
            <CardHeader title={view === "all" ? "Strategy decisions" : "Decision feed"}>
              {view !== "all" && <Badge tone="violet">AR-SHIELD</Badge>}
            </CardHeader>
            {desk?.decisions.map((d) => (
              <div className="row" key={d.screen}>
                <b>
                  {strategyName(d.policy)} · {d.action}
                </b>
                <span>
                  #{d.screen} · AR-S1 score {d.score}/100 · {d.reason}{d.aiModel && ` · ${d.aiModel}`}
                </span>
              </div>
            ))}
            {view !== "all" && page?.recent?.map((r) => (
              <div className="row feedline" key={r.snapshot}>
                <div>
                  <strong>
                    {r.symbol || r.mint.slice(0, 8)} · {reason(r)}
                  </strong>
                  <div className="tiny">
                    {format(r.asOf)} · {r.ruleVersion}
                  </div>
                </div>
                <Badge tone={r.verdict === "PASS" ? "good" : "bad"}>
                  {r.verdict}
                </Badge>
              </div>
            ))}
            {view === "all" && deskPending && <Skeleton label="Loading strategy decisions" />}
            {view === "all" && desk && !desk.decisions.length && <Note>No strategy decisions recorded in this session.</Note>}
            {view === "all" && !desk && !deskPending && <Note>Strategy decisions are unavailable.</Note>}
            {view !== "all" && !page && (failure === query ? <Note>Screening data is unavailable.</Note> : <Skeleton label="Loading decision feed" />)}
            {view !== "all" && page && !page.recent?.length && <Note>Awaiting the first recorded decision.</Note>}
          </Card>
          <Card>
            <CardHeader title="Recent exits">
              <Button onClick={() => select("closed")}>Closed trades</Button>
            </CardHeader>
            {deskPending ? <Skeleton label="Loading recent exits" /> : desk?.recent.length ? (
              desk.recent.map((p) => (
                <div className="row" key={p.id}>
                  <b>
                    {p.symbol} · {p.reason}
                  </b>
                  <span>{amount(p.realized)} USDC net</span>
                </div>
              ))
            ) : (
              <Empty>{desk ? "No reconciled exits in this session." : "Recent exits are unavailable."}</Empty>
            )}
          </Card>
        </div>
      )}
    </>
  );
}
