"use client";

import { useEffect, useState } from "react";
import { Badge, Button, Card, CardHeader, Note } from "../ui/components";
import { useLiveClock } from "../ui/use-live-clock";
import { Skeleton } from "../ui/skeleton";

import { Blitz24 } from "./blitz24";
import { AgentTerminal } from "./terminal";
import { descriptions, usd, date, human, name, rationale, type Board } from "./model";
import { useAgentStream } from "./use-agent-stream";
import "./terminal.css";

export function PaperAgents() {
  const stream = useAgentStream();
  const [board, setBoard] = useState<Board | null>(null);
  const [error, setError] = useState(false);
  const [selected, setSelected] = useState("AR-Blitz/2");
  const [pending, setPending] = useState(false);
  const [blitzNotice, setBlitzNotice] = useState("");
  const [notice, setNotice] = useState("");
  const [refresh, setRefresh] = useState(0);
  const fallback = stream.status === "Reconnecting";
  useEffect(() => {
    const c = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const r = await fetch(fallback ? "/api/paper-agents?scans=1" : "/api/paper-agents", { signal: AbortSignal.any([c.signal, AbortSignal.timeout(8000)]), cache: "no-store" });
        if (!r.ok) throw Error();
        const b: Board = await r.json();
        if (!c.signal.aborted) { setBoard(b); setError(false); }
      } catch { if (!c.signal.aborted) setError(true); }
      finally { if (!c.signal.aborted) timer = setTimeout(read, fallback ? 5000 : 10000); }
    }
    void read();
    return () => { c.abort(); clearTimeout(timer); };
  }, [refresh, fallback]);
  // Refresh account totals once per burst of committed receipts.
  const lastFill = stream.fills[0]?.id;
  useEffect(() => {
    if (!lastFill) return;
    const timer = setTimeout(() => setRefresh(v => v + 1), 200);
    return () => clearTimeout(timer);
  }, [lastFill]);
  const book = board?.agents.find(a => a.policy === selected);
  async function command(action: "resume" | "pause", experiment = false) {
    const target = experiment ? board?.blitz24 : book;
    if (!target || pending) return;
    const notify = experiment ? setBlitzNotice : setNotice;
    const label = "policy" in target ? name(target.policy) : "Blitz 24h";
    setPending(true); notify("");
    try {
      const r = await fetch("/api/paper", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ mode: "PAPER_AGENTS", action, sessionId: target.sessionId, version: target.version, requestId: crypto.randomUUID() }) });
      notify(r.ok ? label + (action === "pause" ? " entries paused. Open positions remain monitored." : " entries resumed.") : "Command declined. Check the worker and risk limits.");
    } catch { notify("Command status unavailable. Check the updated account state."); }
    finally { setPending(false); setRefresh(v => v + 1); }
  }
  const delayed = useLiveClock(now => !board?.checkedAt || now - Date.parse(board.checkedAt) > 20000);
  return <div className="stack">
    {error && <div role="alert" className="error">Agent data unavailable.{board && " Showing the last response."} <Button onClick={() => setRefresh(v => v + 1)}>Retry</Button></div>}
    <AgentTerminal board={board} stream={stream} selected={selected} onSelect={policy => { setSelected(policy); setNotice(""); }} />
    {board?.blitz24 && <Blitz24 run={board.blitz24} pending={pending} error={error} notice={blitzNotice}
      toggle={() => void command(board.blitz24?.state === "RUNNING" ? "pause" : "resume", true)} />}
    <Card className="stack"><CardHeader title="Paper Agents V2 · Performance"><Badge tone="accent">Paper only</Badge></CardHeader>
      <Note>Five independent 30 USDC accounts score fresh market screens with different rules. Each can hold one 1 USDC position. Standard exits use +3%, −2% or 180 seconds and require a fresh sell quote.</Note>
      {!board ? !error && <Skeleton variant="table" label="Loading paper agents" /> : <>
      <p className="note">Started {date(board.startedAt)} · Last market screen {board.latestScreenAt ? date(board.latestScreenAt) : "unavailable"} · {board.evaluated} agent decisions · {delayed ? "Entry workers delayed" : "Entry workers online"}</p>
      <div className="tablewrap"><table><thead><tr>{["Agent", "State", "Scored", "Signals", "Realized net · USDC", "Return", "Equity · USDC", "Open", "Closed", "Win rate", "Max settled drawdown"].map(h => <th key={h}>{h}</th>)}</tr></thead>
        <tbody>{board.agents.map(a => <tr key={a.policy}>
        <td><Button aria-pressed={a.policy === selected} onClick={() => { setSelected(a.policy); setNotice(""); }}>{name(a.policy)}</Button></td>
        <td>{a.fault || (!a.healthy ? "Worker delayed" : human(a.state))}</td><td>{a.evaluated}</td><td>{a.qualified}</td><td>{usd(a.realized)}</td><td>{(a.realized/300000).toFixed(2)}%</td><td>{usd(a.equity)}</td><td>{a.open}</td><td>{a.closed}</td>
        <td>{a.closed ? (100*a.wins/a.closed).toFixed(1) + "%" : "—"}</td><td>{a.settledDrawdownPct.toFixed(2)}%</td></tr>)}</tbody></table></div>
        <Note>Signals count strategy matches before risk checks. Ranked by realized net after simulated fees. Return uses the initial 30 USDC. Win rate and drawdown use settled positions. Equity includes open positions only while their valuation is fresh.</Note>
      {!!board.archive?.length && <details className="pa-archive"><summary>V1 archive · Entries retired</summary>
        <div className="tablewrap"><table><thead><tr><th>Policy</th><th>Decisions</th><th>Realized net · USDC</th><th>Open</th><th>Closed</th><th>Wins</th></tr></thead>
        <tbody>{board.archive.map(a => <tr key={a.policy}><td>{a.policy}</td><td>{a.evaluated}</td><td>{usd(a.realized)}</td><td>{a.open}</td><td>{a.closed}</td><td>{a.wins}</td></tr>)}</tbody></table></div>
      </details>}</>}
    </Card>
    {book && <Card className="stack"><CardHeader title={name(book.policy)}><Badge>{book.policy}</Badge></CardHeader>
      <p>{descriptions[book.policy]}</p>
      <Note>Signal threshold {book.threshold}/100 · The marker on each score bar shows its threshold. A signal still needs fresh quotes and risk approval.</Note>
      <Note>Active cash {usd(book.cash)} · Protected reserve {usd(book.reserve)} · Fee balance {usd(book.feeBalance)} · Fees paid {usd(book.fees)} USDC</Note>
      <div><Button disabled={pending || error || (book.state !== "RUNNING" && (!book.healthy || !!book.fault))} onClick={() => void command(book.state === "RUNNING" ? "pause" : "resume")}>{book.state === "RUNNING" ? "Pause entries" : "Resume entries"}</Button></div>
      {notice && <Note role="status">{notice}</Note>}
      {!!book.hourTrends.length && <><h3>Results by token trend at entry</h3><div className="tablewrap"><table><thead><tr><th>1h price change</th><th>Closed</th><th>Wins</th><th>Realized net · USDC</th></tr></thead><tbody>{book.hourTrends.map(t => <tr key={t.trend}><td>{t.trend}</td><td>{t.closed}</td><td>{t.wins}</td><td>{usd(t.net)}</td></tr>)}</tbody></table></div></>}
      <h3>Recent decisions</h3>{!book.decisions.length ? <Note>Waiting for the first full market screen.</Note> :
      <div className="tablewrap"><table><thead><tr><th>Time</th><th>Token</th><th>Action</th><th>Score</th><th>Reason</th><th>Screen</th></tr></thead><tbody>
      {book.decisions.map(d => <tr key={d.screen}><td>{date(d.at)}</td><td title={d.mint}>{d.symbol || d.mint}</td><td>{d.action === "BUY" ? "BUY INTENT" : d.action}</td><td><details><summary>{d.score}/100</summary>{Object.entries(d.components).map(([key, points]) => <div key={key}>{human(key)} +{points}</div>)}</details></td><td>{rationale(d)}</td><td>{d.screen}</td></tr>)}</tbody></table></div>}
      <h3>Recent positions</h3>{!book.positions.length ? <Note>No simulated fills yet.</Note> : <div className="tablewrap"><table><thead><tr><th>Time</th><th>Token</th><th>State</th><th>Exit reason</th><th>Net · USDC</th></tr></thead><tbody>{book.positions.map(p => <tr key={p.screen}><td>{date(p.at)}</td><td title={p.mint}>{p.symbol || p.mint}</td><td>{human(p.state)}</td><td>{human(p.reason) || "—"}</td><td>{p.net === null ? "—" : usd(p.net)}</td></tr>)}</tbody></table></div>}
    </Card>}
  </div>;
}
