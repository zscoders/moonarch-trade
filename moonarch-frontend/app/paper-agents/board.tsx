"use client";

import { useEffect, useState } from "react";
import { Badge, Button, Card, CardHeader, Note } from "../ui/components";
import { useLiveClock } from "../ui/use-live-clock";
import { Skeleton } from "../ui/skeleton";

const descriptions: Record<string, string> = {
  "AR-Blitz/1": "Buys short-term momentum when trading accelerates and buyers outnumber sellers.",
  "AR-Sage/1": "Looks for a five-minute rebound with buying pressure during a one-hour decline.",
  "AR-Hype/1": "Tracks fresh Jupiter trending listings confirmed by buying pressure and price momentum. Trending is a proxy for attention.",
  "AR-Hex/1": "Requires a strict on-chain screen, broad holder coverage, limited concentration and organic net buying.",
  "AR-Ghost/1": "Waits for price momentum, accelerating activity, organic buying and holder distribution to agree.",
};
type Decision = { screen: string; symbol: string; mint: string; at: string; action: string; reason: string; components: Record<string, number> };
type Position = { screen: string; symbol: string; mint: string; at: string; state: string; reason: string; net: number | null };
type Book = { policy: string; sessionId: string; version: string; state: string; fault: string; healthy: boolean; cash: number; reserve: number; feeBalance: number; fees: number; equity: number | null; realized: number; closed: number; wins: number; open: number; settledDrawdownPct: number; decisions: Decision[]; positions: Position[]; hourTrends: { trend: string; closed: number; wins: number; net: number }[] };
type Board = { startedAt: string; checkedAt: string | null; latestScreenAt: string | null; evaluated: number; agents: Book[] };
const usd = (v: number | null) => v === null ? "Unpriced" : (v / 1e6).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 6 });
const date = (s: string) => new Date(s).toLocaleString("en-GB", { timeZone: "Asia/Jakarta", dateStyle: "short", timeStyle: "medium" }) + " WIB";
const human = (s: string) => s.replace(/([a-z])([A-Z])/g, "$1 $2").replaceAll("_", " ").toLowerCase();
const name = (p: string) => p.split("/")[0];
export function PaperAgents() {
  const [board, setBoard] = useState<Board | null>(null);
  const [error, setError] = useState(false);
  const [selected, setSelected] = useState("AR-Blitz/1");
  const [pending, setPending] = useState(false);
  const [notice, setNotice] = useState("");
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const r = await fetch("/api/paper-agents", { signal: c.signal, cache: "no-store" });
        if (!r.ok) throw Error();
        const b: Board = await r.json();
        if (!c.signal.aborted) { setBoard(b); setError(false); }
      } catch { if (!c.signal.aborted) setError(true); }
      finally { if (!c.signal.aborted) timer = setTimeout(read, 5000); }
    }
    void read();
    return () => { c.abort(); clearTimeout(timer); };
  }, [refresh]);
  const book = board?.agents.find(a => a.policy === selected);
  async function command(action: "resume" | "pause") {
    if (!book || pending) return;
    setPending(true); setNotice("");
    try {
      const r = await fetch("/api/paper", { method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ mode: "PAPER_AGENTS", action, sessionId: book.sessionId, version: book.version, requestId: crypto.randomUUID() }) });
      setNotice(r.ok ? name(book.policy) + (action === "pause" ? " entries paused. Open positions remain monitored." : " entries resumed.") : "Command declined. Check the worker and risk limits.");
    } catch { setNotice("Command status unavailable. Check the updated account state."); }
    finally { setPending(false); setRefresh(v => v + 1); }
  }
  const delayed = useLiveClock(now => !board?.checkedAt || now - Date.parse(board.checkedAt) > 20000);
  return <div className="stack">
    {error && <div role="alert" className="error">Agent data unavailable.{board && " Showing the last response."} <Button onClick={() => setRefresh(v => v + 1)}>Retry</Button></div>}
    <Card className="stack"><CardHeader title="Agent performance"><Badge tone="accent">Paper only</Badge></CardHeader>
      <Note>Five independent 30 USDC accounts share the same screened opportunities and entry quotes. Each can hold one 1 USDC position. Standard exits use +3%, −2% or 180 seconds and require a fresh sell quote.</Note>
      {!board ? !error && <Skeleton variant="table" label="Loading paper agents" /> : <>
      <p className="note">Started {date(board.startedAt)} · Last market screen {board.latestScreenAt ? date(board.latestScreenAt) : "unavailable"} · {board.evaluated} eligible screens evaluated · {delayed ? "Entry worker delayed" : "Entry worker online"}</p>
      <div className="tablewrap"><table><thead><tr>{["Agent", "Entries", "Realized net · USDC", "Equity · USDC", "Open", "Closed", "Win rate", "Max settled drawdown"].map(h => <th key={h}>{h}</th>)}</tr></thead>
        <tbody>{board.agents.map(a => <tr key={a.policy}>
        <td><Button aria-pressed={a.policy === selected} onClick={() => { setSelected(a.policy); setNotice(""); }}>{name(a.policy)}</Button></td>
        <td>{a.fault || (!a.healthy ? "Worker delayed" : human(a.state))}</td><td>{usd(a.realized)}</td><td>{usd(a.equity)}</td><td>{a.open}</td><td>{a.closed}</td>
        <td>{a.closed ? (100*a.wins/a.closed).toFixed(1) + "%" : "—"}</td><td>{a.settledDrawdownPct.toFixed(2)}%</td></tr>)}</tbody></table></div>
        <Note>Ordered by realized net after simulated fees. Win rate and drawdown use settled positions. Equity includes open positions only while their valuation is fresh.</Note></>}
    </Card>
    {book && <Card className="stack"><CardHeader title={name(book.policy)}><Badge>{book.policy}</Badge></CardHeader>
      <p>{descriptions[book.policy]}</p>
      <Note>Active cash {usd(book.cash)} · Protected reserve {usd(book.reserve)} · Fee balance {usd(book.feeBalance)} · Fees paid {usd(book.fees)} USDC</Note>
      <div><Button disabled={pending || error || (book.state !== "RUNNING" && (!book.healthy || !!book.fault))} onClick={() => void command(book.state === "RUNNING" ? "pause" : "resume")}>{book.state === "RUNNING" ? "Pause entries" : "Resume entries"}</Button></div>
      {notice && <Note role="status">{notice}</Note>}
      {!!book.hourTrends.length && <><h3>Results by token trend at entry</h3><div className="tablewrap"><table><thead><tr><th>1h price change</th><th>Closed</th><th>Wins</th><th>Realized net · USDC</th></tr></thead><tbody>{book.hourTrends.map(t => <tr key={t.trend}><td>{t.trend}</td><td>{t.closed}</td><td>{t.wins}</td><td>{usd(t.net)}</td></tr>)}</tbody></table></div></>}
      <h3>Recent decisions</h3>{!book.decisions.length ? <Note>Waiting for the first eligible market screen.</Note> :
      <div className="tablewrap"><table><thead><tr><th>Time</th><th>Token</th><th>Action</th><th>Reason</th><th>Screen</th></tr></thead><tbody>
      {book.decisions.map(d => <tr key={d.screen}><td>{date(d.at)}</td><td title={d.mint}>{d.symbol || d.mint}</td><td>{d.action}</td><td>{human(d.reason)}</td><td>{d.screen}</td></tr>)}</tbody></table></div>}
      <h3>Recent positions</h3>{!book.positions.length ? <Note>No simulated fills yet.</Note> : <div className="tablewrap"><table><thead><tr><th>Time</th><th>Token</th><th>State</th><th>Exit reason</th><th>Net · USDC</th></tr></thead><tbody>{book.positions.map(p => <tr key={p.screen}><td>{date(p.at)}</td><td title={p.mint}>{p.symbol || p.mint}</td><td>{human(p.state)}</td><td>{human(p.reason) || "—"}</td><td>{p.net === null ? "—" : usd(p.net)}</td></tr>)}</tbody></table></div>}
    </Card>}
  </div>;
}
