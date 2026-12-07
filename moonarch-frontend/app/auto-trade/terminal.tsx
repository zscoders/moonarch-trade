"use client";

import {
  Button,
  ButtonLink,
  Select,
  Input,
  Field,
  Card,
  CardHeader,
  PageHeading,
  Badge,
  Note,
  Metric,
} from "../ui/components";

import { Wallet } from "../wallet/wallet";
import { SmartMoney } from "../smart-money/activity";
import { Research } from "./research";
import { WorkspaceShell } from "../ui/workspace-shell";
import { Icon } from "../ui/icons";
import {
  menuHref,
  stageMenus,
  type Menu,
  type Mode,
  type Stage,
} from "../navigation";
import {
  useDesk,
  AiUsage,
  EngineHealth,
  PaperLedger,
  amount,
  paperStrategies,
  portfolioValuationAt,
  strategyName,
  type PaperStrategy,
} from "./paper";
import { useEffect, useState } from "react";
import { Security } from "./security";
import { Screener } from "./screener";
import { PriceChart } from "./price-chart";
import type { MarketFeed, Snapshot } from "./market-data";
import { Ingestion, type SourceState } from "./ingestion";
import { useRouter, useSearchParams } from "next/navigation";

type MenuProps = { menu: Menu; label: string };
type Session = {
  sessionId: string;
  mode: Mode;
  status: string;
  createdAt: string;
  activeUsd: string | null;
  reserveUsd: string | null;
  feeReserveUsd: string | null;
  entryAllowed: boolean;
  exitAllowed: boolean;
  signingAllowed: boolean;
};
type Workspace = { sources: SourceState[]; session: Session; feed: MarketFeed };
const windows = [
  ["m5", "5 min"],
  ["h1", "1 hour"],
  ["h6", "6 hours"],
  ["h24", "24 hours"],
] as const;
const usd = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
});
const compact = new Intl.NumberFormat("en-US", {
  notation: "compact",
  maximumFractionDigits: 2,
  style: "currency",
  currency: "USD",
});
const integer = new Intl.NumberFormat("en-US");
function time(value?: string | null) {
  return value
    ? new Intl.DateTimeFormat("en-GB", {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
        timeZone: "Asia/Jakarta",
      }).format(new Date(value)) + " WIB"
    : "—";
}

function FlowTable({ snapshot }: { snapshot?: Snapshot | null }) {
  return (
    <div className="tablewrap">
      <table>
        <thead>
          <tr>
            <th>WINDOW</th>
            <th>DISTRIBUTION</th>
            <th>BUYS</th>
            <th>SELLS</th>
          </tr>
        </thead>
        <tbody>
          {windows.map(([key, label]) => {
            const f = snapshot?.flow?.[key],
              b = f?.buys,
              s = f?.sells;
            return (
              <tr key={key}>
                <td>{label}</td>
                <td>
                  {b != null && s != null && b + s > 0 ? (
                    <span className="bar market-flow">
                      <i style={{ width: (100 * b) / (b + s) + "%" }} />
                    </span>
                  ) : (
                    "—"
                  )}
                </td>
                <td>{b == null ? "—" : integer.format(b)}</td>
                <td>{s == null ? "—" : integer.format(s)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
export default function Terminal({ menu, label }: MenuProps) {
  const mode = useSearchParams().get("mode") === "SHADOW" ? "SHADOW" : "PAPER";
  return <WorkspaceTerminal key={mode} menu={menu} label={label} mode={mode} />;
}

function WorkspaceTerminal({ menu, label, mode }: MenuProps & { mode: Mode }) {
  const router = useRouter();
  const params = useSearchParams();
  const hasChart = menu === "overview" || menu === "auto-trade";
  const needsDesk = !["research-lab", "wallet", "smart-money"].includes(menu);
  const needsClock =
    hasChart || ["positions", "trade-journal", "engine-health"].includes(menu);

  const [response, setResponse] = useState<Workspace | null>(null);
  const [failedMode, setFailedMode] = useState<Mode | null>(null);
  const [refresh, setRefresh] = useState(0);
  const [clock, setClock] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const res = await fetch("/api/workspace?mode=" + mode, {
          signal: controller.signal,
          cache: "no-store",
        });
        if (!res.ok) throw new Error("Read failed");
        const data: Workspace = await res.json();
        if (data.session.mode !== mode)
          throw new Error("Session mode mismatch");
        if (!controller.signal.aborted) {
          setResponse(data);
          setFailedMode(null);
        }
      } catch {
        if (!controller.signal.aborted) setFailedMode(mode);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(read, 15000);
      }
    }
    void read();
    const tick = needsClock
      ? setInterval(() => setClock(Date.now()), 1000)
      : undefined;
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearInterval(tick);
    };
  }, [mode, refresh, needsClock]);
  function select(next: Mode) {
    if (mode === next) return;
    const url = new URL(window.location.href);
    url.searchParams.set("mode", next);
    window.history.pushState(null, "", url);
  }
  const data = response?.session.mode === mode ? response : null;
  const session = data?.session;
  const paperDesk = useDesk(
    needsDesk ? session?.sessionId : undefined,
    mode,
    hasChart,
    menu === "auto-trade",
  );
  const archive = data?.feed;
  const update = paperDesk.market;
  const feed =
    update?.lastAttempt &&
    (!archive?.lastAttempt ||
      Date.parse(update.lastAttempt) >= Date.parse(archive.lastAttempt))
      ? update
      : archive;
  const snap = feed?.snapshot;
  const desk = paperDesk.data;
  const offline = failedMode === mode;
  const stale =
    snap &&
    clock > Date.parse(snap.observedAt) + (feed?.maxAgeSeconds ?? 90) * 1000;
  const marketConnected =
    update && feed === update && paperDesk.connection === "Streaming";
  const status =
    offline && !marketConnected
      ? "Disconnected"
      : !feed
        ? "Connecting"
        : feed.status === "CURRENT" && !stale
          ? "Current"
          : snap
            ? "Stale"
            : feed.status === "STARTING"
              ? "Awaiting feed"
              : "Unavailable";
  const paper = mode === "PAPER";
  const holding = desk?.rows.some((position) => position.state !== "BUY_PENDING");
  const equity =
    desk && holding && portfolioValuationAt(desk.rows, clock || Date.parse(desk.asOf)) == null
      ? null
      : desk?.equity;
  const money = (s?: string | null) =>
    s == null ? "—" : usd.format(Number(s));
  const capital =
    session?.activeUsd != null &&
    session?.reserveUsd != null &&
    session?.feeReserveUsd != null
      ? Number(session.activeUsd) +
        Number(session.reserveUsd) +
        Number(session.feeReserveUsd)
      : null;
  const state = desk?.state ?? session?.status;
  const engineState = offline
    ? "Disconnected"
    : state
      ? ({
          STANDBY: "Standby",
          RUNNING: "Running",
          PAUSED: "Paused",
          EXIT_ONLY: "Exit only",
          OBSERVING: "Observing",
        }[state] ?? state)
      : "Connecting";
  function selectStage(stage: Stage) {
    router.push(menuHref(stageMenus[stage], mode, stage));
  }

  const engine = (
    <Card className="hero" aria-label="Autonomous engine">
      <div className="engine-head">
        <span className="engine-icon">
          <Icon name="engine" size={24} />
        </span>
        <div>
          <div className="eyebrow">
            Autonomous engine ·{" "}
            {paper
              ? desk?.strategy
                ? strategyName(desk.strategy)
                : "—"
              : "AR-SHIELD"}
          </div>
          <h2>
            <span
              className={
                "dot " +
                (offline || (paper && state !== "RUNNING") ? "idle" : "")
              }
            />
            {engineState}
          </h2>
          <div className="tiny">
            {paper
              ? "Screening → entry → full exit → reconciliation"
              : "Discovery → security screening → recorded decision"}{" "}
            · {paper ? "Paper" : "Live Market"} workspace
          </div>
          {desk?.strategy === "AR-S2/micro-candidate-1" && (
            <Note>{desk.growth?.modelSupport && !desk.growth.modelSupport.hasModel
              ? "Waiting for the first trained AR-S2 model."
              : desk.growth?.modelSupport && !desk.growth.modelSupport.hasBounds
                ? `AR-S2 is collecting eligible training samples (${desk.growth.modelSupport.eligible}). Paper buys are waiting for model coverage.`
                : "Entries require a model BUY for the current screen."}</Note>
          )}
        </div>
        <ButtonLink
          variant="primary"
          href={menuHref("token-intelligence", mode)}
        >
          Review decisions <Icon name="arrow" size={15} />
        </ButtonLink>
      </div>
      <div className="hero-controls">
        {paper && desk ? (
          <>
            <Field className="strategy-field">
              Paper strategy
              <Select
                aria-label="Paper strategy"
                value={desk.strategy ?? ""}
                disabled={paperDesk.busy || !desk.strategy}
                onChange={(event) =>
                  paperDesk.command(
                    "set-strategy",
                    undefined,
                    event.target.value as PaperStrategy,
                  )
                }
              >
                {!desk.strategy && <option value="">Loading…</option>}
                {paperStrategies.map((policy) => (
                  <option key={policy} value={policy}>
                    {strategyName(policy)}
                  </option>
                ))}
              </Select>
            </Field>
            <Button
              disabled={paperDesk.busy}
              onClick={() =>
                paperDesk.command(desk.state === "RUNNING" ? "pause" : "resume")
              }
            >
              {desk.state === "RUNNING"
                ? "Pause entries"
                : "Start / resume Paper"}
            </Button>
            <Button
              disabled={paperDesk.busy || desk.state === "EXIT_ONLY"}
              onClick={() => paperDesk.command("exit-only")}
            >
              Exit only
            </Button>
          </>
        ) : (
          <Badge>Entries disabled</Badge>
        )}
        <span className="lock-state">
          <Icon name="lock" size={14} />
          Signing locked
        </span>
      </div>
    </Card>
  );
  const metrics = (
    <div className="grid g4">
      <Metric
        icon="wallet"
        label={paper ? "Initial capital" : "Workspace capital"}
        value={capital == null ? "—" : usd.format(capital)}
        note={paper ? "Protected reserve included" : "Read-only observation"}
      />
      <Metric
        icon="trend"
        label={paper ? "Virtual equity" : "SOL reference price"}
        value={
          paper
            ? equity == null
              ? "—"
              : "$" + amount(equity)
            : snap
              ? usd.format(Number(snap.priceUsd))
              : "—"
        }
        note={
          paper
            ? "Executable NAV · USDC at modeled parity"
            : "Orca · SOL / USDC"
        }
      />
      <Metric
        icon="positions"
        label="Realized net P&L"
        value={paper && desk ? "$" + amount(desk.realized) : "—"}
        tone={
          desk?.realized && Number(desk.realized) !== 0
            ? Number(desk.realized) > 0
              ? "green"
              : "red"
            : ""
        }
        note={
          paper && desk?.growth
            ? `Net goal per close · $${amount(desk.growth.profitTargetMin)}–$${amount(desk.growth.profitTargetMax)}`
            : paper ? "After both simulated fill fees" : "Read-only observation"
        }
      />
      <Metric
        icon="exposure"
        label="Open exposure"
        value={paper && desk ? "$" + amount(desk.exposure) : "—"}
        note={paper && desk?.growth
          ? `${desk.growth.slotsUsed} / ${desk.growth.slotsLimit} position slots used`
          : paper ? "Reserved or open notional" : "No funded session"}
      />
    </div>
  );
  const chart = (
    <PriceChart
      key={session?.sessionId ?? mode}
      history={archive?.history}
      observations={update?.history}
      snapshot={snap}
      portfolioStatus={
        holding && equity == null && paperDesk.connection === "Streaming"
          ? "Awaiting valuation"
          : paperDesk.connection
      }
      status={status}
      initialCapital={capital}
      createdAt={session?.createdAt}
      equity={desk?.history}
      mode={mode}
    />
  );
  const controls = (
    <Card id="engine-controls">
      <CardHeader title="Engine controls">
        <Badge tone="violet">SAFE MODE</Badge>
      </CardHeader>
      <div className="tradecontrols">
        <Field>
          Mode
          <Select
            aria-label="Engine mode"
            value={mode}
            onChange={(e) => select(e.target.value as Mode)}
          >
            <option value="PAPER">Paper</option>
            <option value="SHADOW">Live Market</option>
          </Select>
        </Field>
        <Field>
          Session capital (USD)
          <Input readOnly value={capital == null ? "—" : capital.toFixed(2)} />
        </Field>
      </div>
      <Field className="checkline">
        <Input type="checkbox" disabled checked={paper} readOnly />
        Auto compounding
      </Field>
      <dl className="kv">
        <dt>Active strategy</dt>
        <dd>{paper ? (desk?.strategy ?? "—") : "Screening only"}</dd>
        <dt>Anti-rug gate</dt>
        <dd>
          <Badge tone="good">REQUIRED</Badge>
        </dd>
        <dt>Active allocation</dt>
        <dd>
          {desk?.cash ? "$" + amount(desk.cash) : money(session?.activeUsd)}
        </dd>
        <dt>Protected reserve</dt>
        <dd>
          {desk?.reserve
            ? "$" + amount(desk.reserve)
            : money(session?.reserveUsd)}
        </dd>
        <dt>Fee buffer</dt>
        <dd>
          {desk?.feeReserve
            ? "$" + amount(desk.feeReserve)
            : money(session?.feeReserveUsd)}
        </dd>
        {paper && desk?.growth && (
          <>
            <dt>Settled equity / milestone</dt>
            <dd>${amount(desk.growth.settledEquity)} / ${amount(desk.growth.milestone)}</dd>
            <dt>Next Paper entry size</dt>
            <dd>{amount(desk.growth.nextEntry)} USDC</dd>
            <dt>Closed in target range / above</dt>
            <dd>{desk.growth.positionsAtTarget} / {desk.growth.positionsAboveTarget} · {desk.growth.closedPositions} closed</dd>
          </>
        )}
        <dt>Live signer</dt>
        <dd>
          <Badge tone="bad">{session ? "Locked" : "—"}</Badge>
        </dd>
        <dt>Session ID</dt>
        <dd title={session?.sessionId}>
          {session?.sessionId.slice(0, 8) ?? "—"}
        </dd>
      </dl>
      <Note>
        {paper
          ? "Paper capital belongs to this session."
          : "Live Market reads public market data."}
      </Note>
    </Card>
  );
  const market = (
    <div className="grid gtrade stack">
      <Card id="pool-activity">
        <CardHeader title="Order flow">
          <Badge>ORCA</Badge>
        </CardHeader>
        <FlowTable snapshot={snap} />
      </Card>
      <Card>
        <CardHeader title="Market snapshot">
          <Badge tone={status === "Current" ? "good" : "warn"}>{status}</Badge>
        </CardHeader>
        <dl className="kv">
          <dt>Market</dt>
          <dd>SOL / USDC</dd>
          <dt>Reference price</dt>
          <dd>{snap ? usd.format(Number(snap.priceUsd)) : "—"}</dd>
          <dt>24h volume</dt>
          <dd>
            {snap?.volume24h == null ? "—" : compact.format(snap.volume24h)}
          </dd>
          <dt>Pool liquidity</dt>
          <dd>
            {snap?.liquidityUsd == null
              ? "—"
              : compact.format(snap.liquidityUsd)}
          </dd>
          <dt>24h change</dt>
          <dd>{snap?.change24h == null ? "—" : snap.change24h + "%"}</dd>
          <dt>Observed at</dt>
          <dd>{time(snap?.observedAt)}</dd>
        </dl>
        {feed && (
          <Note>
            <a
              href={"https://dexscreener.com/solana/" + feed.pool}
              target="_blank"
              rel="noreferrer"
            >
              View pool ↗
            </a>
          </Note>
        )}
      </Card>
    </div>
  );
  const health = (
    <EngineHealth clock={clock} desk={desk} connection={paperDesk.connection} />
  );
  const usage = <AiUsage desk={desk} />;
  const ledger = <PaperLedger desk={desk} />;
  const feeds = <Ingestion sources={data?.sources} offline={offline} />;

  function screening(stage: Stage, view: "all" | "lifecycle" | "decisions") {
    return (
      <Security
        key={stage}
        view={view}
        stage={stage}
        select={selectStage}
        clock={clock}
        desk={desk}
        command={paperDesk.command}
      />
    );
  }

  function content() {
    switch (menu) {
      case "auto-trade":
        return (
          <>
            {engine}
            <Screener clock={clock} pushed={paperDesk.scanner} streaming={paperDesk.connection === "Streaming"} />
            {metrics}
            <div className="grid gtrade stack">
              {chart}
              {controls}
            </div>
            {screening("active", "all")}
            {market}
            <div className="grid gtrade stack">
              {health}
              {usage}
            </div>
            {ledger}
            {feeds}
          </>
        );
      case "overview":
        return (
          <>
            {metrics}
            <div className="stack">{chart}</div>
            {market}
          </>
        );
      case "token-radar":
        return screening("scanning", "lifecycle");
      case "smart-money":
        return <SmartMoney />;
      case "strategies":
        return (
          <Card className="stack">
            <CardHeader title="Strategy registry">
              <ButtonLink href={menuHref("research-lab", mode)}>Walk-forward results</ButtonLink>
            </CardHeader>
            <div className="tablewrap"><table>
              <thead><tr>{["Policy", "Entry decision", "Net TP / SL", "Max hold", "Workspace"].map(title => <th key={title}>{title}</th>)}</tr></thead>
              <tbody>{paperStrategies.map(policy => <tr key={policy}>
                <td>{policy}</td><td>{policy === paperStrategies[0] ? "Baseline score ≥85" : "Calibrated model BUY"}</td>
                <td>{paper && desk?.growth && policy === paperStrategies[1] ? "$5–$10 net / −2%" : "+3% / −2%"}</td>
                <td>{paper && desk?.growth && policy === paperStrategies[1] ? "90 min" : "180 s"}</td>
                <td><Badge tone={paper && desk?.strategy === policy ? "good" : ""}>{!paper ? "Observation" : !desk ? "Loading…" : desk.strategy === policy ? "Selected" : "Available"}</Badge></td>
              </tr>)}</tbody>
            </table></div>
            <Note>Both policies require an AR-Shield PASS and a fresh executable quote.</Note>
            {paper && <ButtonLink href={menuHref("auto-trade", mode)}>Select Paper strategy</ButtonLink>}
          </Card>
        );
      case "token-intelligence":
        return screening(
          params.get("stage") === "candidates" ? "candidates" : "rejected",
          "lifecycle",
        );
      case "positions":
        return screening("active", "lifecycle");
      case "trade-journal":
        return (
          <>
            {screening("closed", "lifecycle")}
            {ledger}
          </>
        );
      case "risk-center":
        return screening("active", "decisions");
      case "settings":
        return controls;
      case "engine-health":
        return (
          <>
            {health}
            {feeds}
          </>
        );
      case "ai-usage":
        return usage;
      case "wallet":
        return <Wallet mode={mode} />;
      case "research-lab":
        return <Research mode={mode} />;
    }
  }

  return (
    <WorkspaceShell
      menu={menu}
      mode={mode}
      label={label}
      select={select}
      online={
        offline
          ? "API disconnected"
          : session
            ? "Terminal online"
            : "Connecting"
      }
    >
      {menu !== "research-lab" && (
        <PageHeading
          title={label}
          description={
            menu === "auto-trade"
              ? "Deterministic token screening · Solana spot · " +
                (paper ? "paper session" : "live market observation")
              : undefined
          }
        />
      )}
      {offline && (
        <div className="error" role="alert">
          Workspace connection lost.
          <Button onClick={() => setRefresh((n) => n + 1)}>
            Retry connection
          </Button>
        </div>
      )}
      {paper && paperDesk.notice && (
        <p role="status" className="notice">
          {paperDesk.notice}
        </p>
      )}
      {content()}
    </WorkspaceShell>
  );
}
