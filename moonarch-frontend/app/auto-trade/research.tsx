"use client";

import {
  Button,
  Choice,
  Select,
  Field,
  Card,
  CardHeader,
  PageHeading,
  Badge,
  Note,
  Empty,
  Metric,
} from "../ui/components";

import { useSearchParams } from "next/navigation";
import { Skeleton } from "../ui/skeleton";
import { useEffect, useState } from "react";

type Head = { train: number; calibration: number; state: string };
type Performance = {
  trades: number;
  unresolved: number;
  realized: number;
  endingNav: number | null;
  winRate: number | null;
  expectancy: number | null;
  closedDrawdownPct: number | null;
};
type Validation = {
  n: number;
  brier?: number | null;
  ece?: number | null;
  mae?: number | null;
  calibrated?: boolean;
};
type Fold = {
  name: string;
  start: string;
  end: string;
  test: number;
  labeled: number;
  eligible?: number;
  eligibleFullExits?: number;
  modelDecisions?: { buy: number; resolved: number; censored: number; meanNet: number | null };
  heads: Record<string, Head>;
  metrics: Record<string, Performance>;
  validation: Record<string, Validation>;
};
type Report = {
  runId: string;
  status: string;
  screens: number;
  mints: number;
  passed: number;
  labels: number;
  mature: number;
  quotes: number;
  outcomes: Record<string, number>;
  folds: Fold[];
  manifest: {
    screenThrough: number;
    quoteThrough: number;
    datasetHash: string;
    codeHash: string;
    baseline: string;
    policy: string;
  };
};
type Result = {
  mode: string;
  report: Report | null;
  runs: { id: string; createdAt: string }[];
  predictions: {
    screen: string;
    symbol: string;
    action: string;
    reason: string;
    at: string;
    mean?: number | null;
  }[];
};

const fmt = (n: number | null | undefined, places = 3) =>
  n == null
    ? "—"
    : n.toLocaleString("en-US", { maximumFractionDigits: places });
const pct = (n?: number | null) => (n == null ? "—" : fmt(100 * n, 1) + "%");
const date = (v: string) =>
  new Date(v).toLocaleString("en-GB", {
    timeZone: "Asia/Jakarta",
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
const label = (s: string) => s.toLowerCase().replaceAll("_", " ");

export function Research({ mode }: { mode: "PAPER" | "SHADOW" }) {
  const params = useSearchParams();
  const run = params.get("run") ?? "";
  const foldParam = params.get("fold");
  const foldName =
    foldParam === "Fold 1" || foldParam === "Fold 2" ? foldParam : "Holdout";
  function setFilter(key: string, value: string) {
    const url = new URL(window.location.href);
    if (value) url.searchParams.set(key, value);
    else url.searchParams.delete(key);
    window.history.replaceState(null, "", url);
  }
  const [data, setData] = useState<{ key: string; value: Result } | null>(null);
  const [revision, refresh] = useState(0);
  const [error, fail] = useState(false);
  const query = new URLSearchParams({
    mode,
    ...(run ? { run } : {}),
  }).toString();
  useEffect(() => {
    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const res = await fetch("/api/research?" + query, {
          cache: "no-store",
          signal: abort.signal,
        });
        if (!res.ok) throw Error();
        const v: Result = await res.json();
        if (v.mode !== mode) throw Error();
        if (!abort.signal.aborted) {
          setData({ key: query, value: v });
          fail(false);
        }
      } catch {
        if (!abort.signal.aborted) fail(true);
      } finally {
        if (!abort.signal.aborted) timer = setTimeout(load, 30000);
      }
    }
    void load();
    return () => {
      abort.abort();
      clearTimeout(timer);
    };
  }, [query, mode, revision]);
  const result = data?.key === query ? data.value : null;
  const r = result?.report;
  const fold = r?.folds.find((f) => f.name === foldName);
  return (
    <section className="research" aria-labelledby="research-heading">
      <PageHeading
        id="research-heading"
        title="Research Lab"
        description="AR-S2 candidate · local CPU · frozen market replay"
      >
        <Button onClick={() => refresh((n) => n + 1)}>Refresh results</Button>
      </PageHeading>
      {error && (
        <p className="error" role="alert">
          Research data is unavailable. Refresh results to reconnect.{" "}
          {run && (
            <Button onClick={() => setFilter("run", "")}>
              Open latest run
            </Button>
          )}
        </p>
      )}
      {!result && !error ? <Card><Skeleton variant="table" label="Loading research run" /></Card> : !r ? (
        <Card as="div" className="empty">
          {error
            ? "Awaiting research data."
            : "Awaiting the first local training run."}
        </Card>
      ) : (
        <>
          <div className="research-toolbar">
            <Field>
              Training run{" "}
              <Select
                aria-label="Training run"
                value={run}
                onChange={(e) => setFilter("run", e.target.value)}
              >
                <option value="">Latest run</option>
                {run && !result?.runs.some((item) => item.id === run) && (
                  <option value={run}>{run.slice(0, 8)}</option>
                )}
                {result?.runs.map((item) => (
                  <option key={item.id} value={item.id}>
                    {date(item.createdAt)} WIB · {item.id.slice(0, 8)}
                  </option>
                ))}
              </Select>
            </Field>
            <Badge tone={r.status === "EVALUATED" ? "good" : "warn"}>
              Model · {label(r.status)}
            </Badge>
          </div>
          <div className="grid g4 research-stats">
            {[
              ["Replay snapshots", r.screens, r.mints + " mints"],
              ["AR-Shield passed", r.passed, "At decision time"],
              [
                "Labeled outcomes",
                r.labels,
                (r.outcomes.CENSORED ?? 0) + " censored",
              ],
              ["Exit probes", r.quotes, "Exact token quantity"],
            ].map(([title, value, note]) => (
              <Metric key={title} label={title} value={value} note={note} />
            ))}
          </div>
          <Card className="stack">
            <CardHeader title="Walk-forward comparison">
              <span className="tiny">USDC · 30 starting NAV</span>
            </CardHeader>
            <div className="tabs" aria-label="Evaluation window">
              {r.folds.map((f) => (
                <Choice
                  selected={f.name === foldName}
                  onClick={() => setFilter("fold", f.name)}
                  key={f.name}
                >
                  {f.name}
                </Choice>
              ))}
            </div>
            {fold ? (
              <>
                <Note>
                  {date(fold.start)} – {date(fold.end)} WIB · {fold.test}{" "}
                  snapshots · {fold.labeled} labeled
                  {fold.eligible != null &&
                    ` · ${fold.eligible} eligible for entry`}
                </Note>
                {fold.eligible === 0 ? (
                  <Note>No entry passed the strategy gates in this window.</Note>
                ) : fold.eligibleFullExits != null && (
                  <Note>{fold.eligibleFullExits} eligible entries have all 12 valid exit quotes.</Note>
                )}
                {fold.modelDecisions && (
                  <Note>
                    AR-S2 BUY signals at 1 USDC each · {fold.modelDecisions.buy} total
                    {" "}· {fold.modelDecisions.resolved} with a known exit · {fold.modelDecisions.censored} with an incomplete exit path.
                    {fold.modelDecisions.meanNet != null && ` Resolved signals averaged ${fmt(fold.modelDecisions.meanNet)} USDC net.`}
                    {fold.metrics["AR-S2"].unresolved > 0 && " The portfolio replay stops at the first unresolved position."}
                  </Note>
                )}
                <div className="tablewrap">
                  <table>
                    <thead>
                      <tr>
                        {[
                          "Strategy",
                          "Entries",
                          "Closed",
                          "Unresolved",
                          "Net P&L",
                          "Ending NAV",
                          "Win rate",
                          "Expectancy",
                        ].map((s) => (
                          <th key={s}>{s}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {["AR-S1", "AR-S2", "Momentum", "Wait"].map((k) => {
                        const m = fold.metrics[k];
                        return (
                          <tr key={k}>
                            <td>{k}</td>
                            <td>{m.trades + m.unresolved}</td>
                            <td>{m.trades}</td>
                            <td>{m.unresolved}</td>
                            <td
                              className={
                                m.realized > 0
                                  ? "green"
                                  : m.realized < 0
                                    ? "red"
                                    : ""
                              }
                            >
                              {fold.test ? fmt(m.realized) : "—"}
                            </td>
                            <td>{fold.test ? fmt(m.endingNav) : "—"}</td>
                            <td>{pct(m.winRate)}</td>
                            <td>{fmt(m.expectancy)}</td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
                {fold.test === 0 ? (
                  <Note>No replay snapshots in this purged window.</Note>
                ) : (
                  fold.metrics["AR-S1"].trades +
                    fold.metrics["AR-S2"].trades ===
                    0 && (
                    <Note>
                      {fold.eligible === 0
                        ? "No snapshot passed all security and entry checks in this window."
                        : "Neither strategy closed a trade in this window."}
                    </Note>
                  )
                )}
              </>
            ) : (
              <Empty>Collecting complete 180-second outcome windows.</Empty>
            )}
          </Card>
          <div className="grid equal stack research-pair">
            <Card>
              <CardHeader title="Model diagnostics">
                <Badge>{foldName}</Badge>
              </CardHeader>
              {!fold ? (
                <Empty>Awaiting evaluation.</Empty>
              ) : (
                <div className="tablewrap">
                  <table>
                    <thead>
                      <tr>
                        {[
                          "Head",
                          "Fit / cal",
                          "State",
                          "Test labels",
                          "Brier / ECE or MAE",
                        ].map((s) => (
                          <th key={s}>{s}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {[
                        ["risk", "AR-Shield"],
                        ["alpha", "AR-Alpha"],
                        ["exit", "AR-Exit"],
                      ].map(([k, title]) => {
                        const h = fold.heads[k],
                          v = fold.validation[k];
                        return (
                          <tr key={k}>
                            <td>{title}</td>
                            <td>
                              {h.train} / {h.calibration}
                            </td>
                            <td>{label(h.state)}</td>
                            <td>{v.n}</td>
                            <td>
                              {k === "exit"
                                ? "MAE " + fmt(v.mae)
                                : fmt(v.brier) + " / " + fmt(v.ece)}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
              <Note>
                Shield estimates observed sell-route failure or a loss of at
                least 50%. Alpha targets net take-profit. Exit estimates returns
                after fees.
              </Note>
            </Card>
            <Card>
              <CardHeader title="Local inference">
                <Badge>RESEARCH ONLY</Badge>
              </CardHeader>
              {result?.predictions.length ? (
                <div className="tablewrap">
                  <table>
                    <thead>
                      <tr>
                        <th>Token</th>
                        <th>Snapshot</th>
                        <th>Decision</th>
                        <th>Reason</th>
                      </tr>
                    </thead>
                    <tbody>
                      {result.predictions.map((p) => (
                        <tr key={p.screen}>
                          <td>{p.symbol}</td>
                          <td title={date(p.at) + " WIB"}>#{p.screen}</td>
                          <td>
                            <Badge
                              tone={
                                p.action === "BLOCK"
                                  ? "bad"
                                  : p.action === "WAIT"
                                    ? "warn"
                                    : "good"
                              }
                            >
                              {p.action}
                            </Badge>
                          </td>
                          <td>{label(p.reason)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                <Empty>Awaiting local inference.</Empty>
              )}
            </Card>
          </div>
          <Card as="details" className="stack research-manifest">
            <summary>Replay manifest</summary>
            <dl className="kv">
              <dt>Run</dt>
              <dd>{r.runId}</dd>
              <dt>Dataset SHA-256</dt>
              <dd>{r.manifest.datasetHash}</dd>
              <dt>Code SHA-256</dt>
              <dd>{r.manifest.codeHash}</dd>
              <dt>Screen / quote watermark</dt>
              <dd>
                {r.manifest.screenThrough} / {r.manifest.quoteThrough}
              </dd>
              <dt>Policies</dt>
              <dd>
                {r.manifest.baseline} · {r.manifest.policy}
              </dd>
            </dl>
          </Card>
        </>
      )}
    </section>
  );
}
