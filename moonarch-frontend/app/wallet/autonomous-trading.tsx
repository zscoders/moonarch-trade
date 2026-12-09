"use client";

import { useState } from "react";
import { Badge, Button, Card, CardHeader, Field, Input, Note, Select } from "../ui/components";
import { paperStrategies, strategyName } from "../auto-trade/paper";
import type { TradingPlan, WalletExecution } from "./phantom-trading";

export type SignerLimits = {
  wallet: string;
  maxBuyUsdcAtoms: number;
  dailyBuyUsdcAtoms: number;
  slippageBps: number;
  maxTransactions24h: number;
};

type Props = {
  address: string;
  limits?: SignerLimits | null;
  plan?: TradingPlan | null;
  history?: WalletExecution[] | null;
  request: (payload: Record<string, unknown>) => Promise<unknown>;
};

export function AutonomousTrading({ address, limits, plan, history, request }: Props) {
  const [saved, setSaved] = useState<TradingPlan | null>(null);
  const current = saved && saved.revision > (plan?.revision ?? 0) ? saved : plan;
  const running = !!current?.enabled;
  const [strategy, setStrategy] = useState(plan?.strategy ?? paperStrategies[0]);
  const [budget, setBudget] = useState(String((plan?.budgetUsdcAtoms ?? Math.min(20_000_000, limits?.dailyBuyUsdcAtoms ?? 20_000_000)) / 1e6));
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const maxBudget = Math.min(50, (limits?.dailyBuyUsdcAtoms ?? 0) / 1e6);
  const status = current?.workerStatus?.replaceAll("_", " ").toLowerCase();

  async function change() {
    setBusy(true);
    try {
      const next = await request({ action: running ? "stop-phantom" : "start-autonomous", address,
        plan: { strategy, budgetUsdcAtoms: Math.round(Number(budget) * 1e6) } }) as TradingPlan;
      setSaved(next);
      setMessage(next.enabled ? "Autonomous trading started. You can close this page." : "Stopped new orders. Already signed transactions may still settle. Open positions remain in your wallet.");
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not update autonomous trading.");
    } finally {
      setBusy(false);
    }
  }

  return <Card>
    <CardHeader title="24/7 trading with Phantom"><Badge tone={running ? "good" : ""}>{running ? "ENABLED" : "STOPPED"}</Badge></CardHeader>
    <p className="wallet-address">{address}</p>
    <Note>The server monitors entries and exits while your browser is closed. Swap proceeds return to this wallet. Reconnect Phantom to change settings after your login expires.</Note>
    {limits ? <Note>BUY up to {limits.maxBuyUsdcAtoms / 1e6} USDC per order. Signer limit {limits.dailyBuyUsdcAtoms / 1e6} USDC per rolling 24 hours. Maximum slippage {limits.slippageBps / 100}%. SOL pays network fees and token account rent.</Note> : <Note>The isolated signer is unavailable. New trades require a reachable signer.</Note>}
    <Field>Strategy<Select value={strategy} disabled={running || busy} onChange={e => setStrategy(e.target.value)}>{paperStrategies.map(s => <option key={s} value={s}>{strategyName(s)}</option>)}</Select></Field>
    <Field>Rolling 24-hour buy limit (USDC)<Input type="number" min={1} max={maxBudget} step="0.01" value={budget} disabled={running || busy} onChange={e => setBudget(e.target.value)} /></Field>
    <Button disabled={busy || (!running && (!limits || !Number.isFinite(Number(budget)) || Number(budget) < 1 || Number(budget) > maxBudget))} onClick={() => void change()}>{running ? "Stop autonomous trading" : "Start autonomous trading"}</Button>
    {running && status && <p>Worker · {status}{current?.workerCheckedAt && <> · Last checked {new Date(current.workerCheckedAt).toLocaleString()}</>}</p>}
    {message && <p role="status">{message}</p>}
    {!!history?.length && <ul>{history.map((fill, index) => <li key={fill.Signature || fill.At + index}>{fill.Side} · {fill.State} · {fill.Mint.slice(0, 8)}… {fill.Signature && <a href={`https://explorer.solana.com/tx/${fill.Signature}`} target="_blank" rel="noreferrer">View transaction</a>}</li>)}</ul>}
  </Card>;
}
