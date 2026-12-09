"use client";

import { useEffect, useRef, useState } from "react";
import type { VersionedTransaction } from "@solana/web3.js";
import { Badge, Button, Card, CardHeader, Field, Input, Note, Select } from "../ui/components";
import { paperStrategies, strategyName } from "../auto-trade/paper";

export type TradingPlan = { strategy: string; budgetUsdcAtoms: number; revision: number; enabled: boolean; autonomous?: boolean; workerStatus?: string; workerCheckedAt?: string | null };
export type WalletExecution = { Side: string; Mint: string; State: string; Signature?: string; At: string };
export type SigningWallet = {
  isPhantom: boolean;
  publicKey?: { toString(): string };
  signTransaction(transaction: VersionedTransaction): Promise<VersionedTransaction>;
};
type Offer = { status: string; id: string; side: string; mint: string; wire: string; expiresAt: string };
type Props = {
  address: string;
  available: boolean;
  plan?: TradingPlan | null;
  history?: WalletExecution[] | null;
  provider: () => SigningWallet | undefined;
  request: (payload: Record<string, unknown>) => Promise<unknown>;
};
const statuses: Record<string, string> = {
  WAIT: "Waiting for a qualifying signal or exit.",
  SIGNED: "Waiting for Solana to finalize the signed transaction.",
  OFFERED: "Another active request is awaiting a wallet signature.",
  ROUTE_OUTSIDE_LIMITS: "The current route did not pass the mainnet checks. Monitoring continues.",
  PROVIDER_UNAVAILABLE: "Waiting for the market data provider.",
  UNCONFIRMED: "Solana has not confirmed the previous signature. New trades are on hold.",
  MISMATCH: "Trading stopped. The finalized receipt needs review.",
};
export function PhantomTrading({ address, available, plan, history, provider, request }: Props) {
  const [strategy, setStrategy] = useState(plan?.strategy ?? paperStrategies[0]);
  const [budget, setBudget] = useState(String((plan?.budgetUsdcAtoms ?? 20_000_000) / 1e6));
  const [revision, setRevision] = useState(0);
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [stoppedRevision, setStoppedRevision] = useState(0);
  const active = useRef(0);
  const mounted = useRef(false);
  const requestRef = useRef(request);
  useEffect(() => { requestRef.current = request; }, [request]);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; active.current = 0; };
  }, []);

  useEffect(() => {
    if (!revision) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const valid = () => !stopped && active.current === revision && provider()?.publicKey?.toString() === address;
    const next = async () => {
      try {
        if (!valid()) return;
        const offer = await requestRef.current({ action: "next-phantom", address, revision }) as Offer;
        if (!valid()) return;
        if (offer.wire) {
          const { VersionedTransaction } = await import("@solana/web3.js");
          if (!valid() || Date.parse(offer.expiresAt) <= Date.now()) return;
          const tx = VersionedTransaction.deserialize(Uint8Array.from(atob(offer.wire), c => c.charCodeAt(0)));
          if (tx.message.header.numRequiredSignatures !== 1 || tx.message.staticAccountKeys[0]?.toBase58() !== address) throw Error("The order payer does not match the connected Phantom wallet.");
          setMessage(`Review the ${offer.side} for ${offer.mint} in Phantom.`);
          const signer = provider();
          if (!signer?.isPhantom || !valid()) return;
          const signed = await signer.signTransaction(tx);
          if (!valid()) return;
          if (Date.parse(offer.expiresAt) <= Date.now()) throw Error("The quote expired while Phantom was open.");
          await requestRef.current({ action: "accept-phantom", address, id: offer.id,
            signed: btoa(String.fromCharCode(...signed.serialize())) });
          if (valid()) setMessage(statuses.SIGNED);
        } else {
          setMessage(statuses[offer.status] || offer.status);
        }
      } catch (e) {
        if (!stopped) {
          active.current = 0;
          setRevision(0);
          setMessage(e instanceof Error ? e.message : "Trading paused. Check your Phantom connection.");
        }
      } finally {
        if (valid()) timer = setTimeout(next, 4000);
      }
    };
    void next();
    return () => { stopped = true; clearTimeout(timer); };
  }, [revision, address, provider]);

  async function change(start: boolean) {
    active.current = 0;
    setRevision(0);
    setBusy(true);
    try {
      if (start && provider()?.publicKey?.toString() !== address) throw Error("Reconnect this Phantom address before starting.");
      const next = await request({ action: start ? "start-phantom" : "stop-phantom", address,
        plan: { strategy, budgetUsdcAtoms: Math.round(Number(budget) * 1e6) } }) as TradingPlan;
      if (!mounted.current) return;
      if (start && provider()?.publicKey?.toString() === address) {
        active.current = next.revision;
        setRevision(next.revision);
      }
      if (!start) setStoppedRevision(next.revision);
      setMessage(start ? statuses.WAIT : "Stopped. Your tokens remain in Phantom.");
    } catch (e) {
      if (mounted.current) setMessage(e instanceof Error ? e.message : "Could not update trading.");
    } finally { if (mounted.current) setBusy(false); }
  }

  return <Card id="phantom-mainnet">
    <CardHeader title="Browser trading with Phantom"><Badge tone={revision ? "good" : ""}>SOLANA MAINNET</Badge></CardHeader>
    <p className="wallet-address">{address}</p>
    <Note>Keep this page open for entries and exits. Reconnect when your 30-minute wallet session expires. Phantom requests approval for each swap unless Auto-Confirm is active for this site. Buys spend 1 USDC each. SOL pays transaction fees and token account rent.</Note>
    <Field>Strategy<Select value={strategy} disabled={!!revision || busy} onChange={e => setStrategy(e.target.value)}>{paperStrategies.map(s => <option value={s} key={s}>{strategyName(s)}</option>)}</Select></Field>
    <Field>Rolling 24-hour buy limit (USDC)<Input type="number" min={20} max={50} step="0.01" value={budget} disabled={!!revision || busy} onChange={e => setBudget(e.target.value)} /></Field>
    {available ? <Button disabled={busy || !Number.isFinite(Number(budget)) || Number(budget)<20 || Number(budget)>50}
      onClick={() => void change(!revision)}>{revision ? "Stop live trading" : "Start live trading with Phantom"}</Button> :
      <Note>Mainnet execution is disabled on this deployment.</Note>}
    {!revision && plan?.enabled && plan.revision>stoppedRevision && <Button disabled={busy} onClick={() => void change(false)}>Stop all sessions for this wallet</Button>}
    {message && <p role="status">{message}</p>}
    {!!history?.length && <ul>{history.map((f,i) => <li key={f.Signature || f.At + i}>{f.Side} · {f.State} · {f.Mint.slice(0,8)}… {f.Signature && <a href={`https://explorer.solana.com/tx/${f.Signature}`} target="_blank" rel="noreferrer">View transaction</a>}</li>)}</ul>}
  </Card>;
}
