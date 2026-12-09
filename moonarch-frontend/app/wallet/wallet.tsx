"use client";

import { Button, Card, CardHeader, Badge, Note, Empty } from "../ui/components";

import { useEffect, useState } from "react";
import type { Mode } from "../navigation";
import { PhantomBalances } from "./phantom-balances";
import { Skeleton } from "../ui/skeleton";

import { AutonomousTrading, type SignerLimits } from "./autonomous-trading";
import { SignerEnrollment } from "./signer-enrollment";
import { VaultTrading } from "./vault-trading";
import { PhantomTrading, type SigningWallet, type TradingPlan, type WalletExecution } from "./phantom-trading";

type Phantom = SigningWallet & {
  isPhantom: boolean;
  publicKey?: { toString(): string };
  connect(): Promise<{ publicKey: { toString(): string } }>;
  disconnect(): Promise<void>;
  signMessage(
    message: Uint8Array,
    encoding: "utf8",
  ): Promise<{ signature: Uint8Array }>;
  on?(event: string, listener: () => void): void;
  removeListener?(event: string, listener: () => void): void;
};
const provider = (): Phantom | undefined =>
  (window as Window & { phantom?: { solana?: Phantom } }).phantom?.solana;
type Preview = {
  status: string;
  reason: string;
  requestId: string;
  messageHash: string;
  minimumOut: string;
  version: string;
};
type Entry = {
  id: string;
  state: string;
  signature: string;
  spent: string | null;
  received: string | null;
  fee: string | null;
};
type Info = {
  depositState?: "UNCONFIGURED" | "UNAVAILABLE" | "FINALIZED";
  privateDeposit?: { address: string; genesis: string; slot: number; lamports: string; usdcAtoms: string } | null;
  mode: Mode;
  address: string;
  phantomMainnet?: boolean;
  vaultConfigured?: boolean;
  signerConfigured?: boolean;
  multiWallet?: boolean;
  managedWallets?: { address: string; limits: SignerLimits; plan?: TradingPlan | null }[] | null;
  signerLimits?: SignerLimits | null;
  tradePlan?: TradingPlan;
  phantomHistory?: WalletExecution[];
  watchAddress?: string;
  policy: string;
  preview: Preview | null;
  localExecutions: Entry[] | null;
};
async function request(mode: Mode, payload?: Record<string, unknown>) {
  const res = await fetch("/api/wallet?mode=" + mode, {
    method: payload ? "POST" : "GET",
    headers: payload ? { "Content-Type": "application/json" } : undefined,
    body: payload ? JSON.stringify({ ...payload, mode }) : undefined,
    cache: "no-store",
  });
  if (!res.ok)
    throw Error(
      res.status === 401
        ? "Login proof expired or was rejected. Connect again."
         : res.status === 409 ? "Trading settings changed or the quote expired. Restart to use the latest settings."
        : res.status === 422 ? "The signer rejected this request. Check the key, limits and wallet ownership, then try again."
        : "Wallet service unavailable. Try again.",
    );
  return res.json();
}
export function Wallet({ mode }: { mode: Mode }) {
  const [data, setData] = useState<Info | null>(null);
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [revision, refresh] = useState(0);
  useEffect(() => {
    let active = true;
    let revoked = false;
    const load = () =>
      request(mode)
        .then((v) => {
          if (active && v.mode === mode) setData(revoked ? { ...v, address: "" } : v);
        })
        .catch(() => {
          if (active) setMessage("Wallet service unavailable.");
        });
    void load();
    const timer = setInterval(load, 30000);
    const phantom = provider();
    const invalidate = () => {
      if (active) {
        revoked = true;
        setData((d) => (d ? { ...d, address: "" } : null));
        void request(mode, { action: "logout" })
          .then(load)
          .catch(() => {
            if (active) setMessage("Could not revoke the wallet session.");
          });
      }
    };
    phantom?.on?.("accountChanged", invalidate);
    phantom?.on?.("disconnect", invalidate);
    return () => {
      active = false;
      clearInterval(timer);
      phantom?.removeListener?.("accountChanged", invalidate);
      phantom?.removeListener?.("disconnect", invalidate);
    };
  }, [mode, revision]);
  async function act(action: "connect" | "logout" | "preview") {
    if (busy) return;
    setBusy(true);
    setMessage("");
    try {
      const phantom = provider();
      if (action === "connect") {
        if (!phantom?.isPhantom) {
          setMessage("Open this page in a browser with Phantom installed.");
          return;
        }
        const { publicKey } = await phantom.connect();
        const address = publicKey.toString();
        const c = await request(mode, { action: "challenge", address });
        const proof = await phantom.signMessage(
          new TextEncoder().encode(c.message),
          "utf8",
        );
        if (phantom.publicKey?.toString() !== address)
          throw Error("Wallet account changed. Connect again.");
        await request(mode, {
          action: "verify",
          id: c.id,
          signature: btoa(String.fromCharCode(...proof.signature)),
        });
      } else if (action === "logout") {
        await request(mode, { action: "logout" });
        setData(d => d ? { ...d, address: "" } : null);
        await phantom?.disconnect();
      } else
        await request(mode, { action: "preview", id: crypto.randomUUID() });
      refresh((n) => n + 1);
    } catch (err) {
      setMessage(
        err instanceof Error ? err.message : "Wallet request was interrupted.",
      );
    } finally {
      setBusy(false);
    }
  }
  if (!data) {
    if (!message) return <Card><Skeleton label="Loading wallet" /></Card>;
    return <div role="alert" className="error">{message} <Button onClick={() => {
      setMessage(""); refresh(n => n + 1);
    }}>Retry</Button></div>;
  }
  const p = data.preview;
  return (
    <div className="wallet-desk">
      <div className="grid equal">
        <Card>
          <CardHeader title="Phantom identity">
            <Badge tone={data?.address ? "good" : ""}>
              {data?.address ? "VERIFIED" : "DISCONNECTED"}
            </Badge>
          </CardHeader>
          {!data?.address && <Note>Sign a one-time message to view your Solana balances.</Note>}
          {data?.address && <p className="wallet-address">{data.address}</p>}
          <Button
            className="stack"
            disabled={busy || !data}
            onClick={() => act(data?.address ? "logout" : "connect")}
          >
            {data?.address ? "Disconnect" : "Connect Phantom"}
          </Button>
        </Card>
        {data.watchAddress && <Card>
          <CardHeader title="Shadow preview address">
            <Badge>WATCH ONLY</Badge>
          </CardHeader>
          <Note>Solana mainnet · unsigned Shadow orders</Note>
          <p className="wallet-address">
            {data.watchAddress || "Address unavailable"}
          </p>
          <Note>Preview address only. Keep funds in your own wallet.</Note>
        </Card>}
      </div>
      {data.multiWallet && <Card>
        <CardHeader title="Your 24/7 wallets" />
        <Note>Connect each Phantom account once to register it. Switching accounts or disconnecting does not stop an enabled bot. Select a wallet in Phantom and reconnect to start it or change its limits.</Note>
        {data.managedWallets === null ? <Note>Wallet list unavailable. Retrying automatically.</Note> : !data.managedWallets?.length ? <Note>No wallets registered yet.</Note> : <ul>{data.managedWallets.map(wallet => <li key={wallet.address}>
          <p className="wallet-address">{wallet.address}</p>
          <p>{wallet.plan?.enabled ? "RUNNING" : "STOPPED"} · {wallet.limits.dailyBuyUsdcAtoms / 1e6} USDC / 24h · {wallet.limits.slippageBps / 100}% slippage</p>
          {wallet.plan?.workerCheckedAt && <p>Last checked {new Date(wallet.plan.workerCheckedAt).toLocaleString()}</p>}
          {wallet.plan?.enabled && <Button disabled={busy} onClick={async () => {
            setBusy(true);
            try { await request(mode, { action: "stop-managed-wallet", address: wallet.address }); refresh(n => n + 1); }
            catch (error) { setMessage(error instanceof Error ? error.message : "Could not stop wallet."); }
            finally { setBusy(false); }
          }}>Stop this wallet</Button>}
        </li>)}</ul>}
      </Card>}
      {data?.mode === mode && data.address && data.multiWallet && <SignerEnrollment
        key={"enrollment" + data.address + JSON.stringify(data.signerLimits)} address={data.address}
        limits={data.signerLimits} provider={provider} request={payload => request(mode, payload)} onSaved={() => refresh(n => n + 1)} />}
      {data?.mode === mode && data.address && (
        <PhantomBalances key={mode + data.address} mode={mode} address={data.address} />
      )}
      {data?.mode === mode && data.address && data.vaultConfigured && <VaultTrading key={"vault"+data.address}
        address={data.address} provider={provider} request={payload => request(mode,payload)} />}
      {data?.mode === mode && data.address && (data.signerConfigured || data.tradePlan?.autonomous) && <AutonomousTrading key={"autonomous" + data.address + mode}
        address={data.address} limits={data.signerLimits} plan={data.tradePlan} history={data.phantomHistory}
        request={async payload => { const result = await request(mode, payload); refresh(n => n + 1); return result; }} />}
      {data?.mode === mode && data.address && !data.signerConfigured && !data.tradePlan?.autonomous && <PhantomTrading key={data.address + mode}
        address={data.address} available={!!data.phantomMainnet} plan={data.tradePlan} history={data.phantomHistory}
        provider={provider} request={p => request(mode, p)} />}
      {data?.address && data.depositState === "UNAVAILABLE" && (
        <Note>Private validator deposit balances are unavailable.</Note>
      )}
      {data?.address && data.privateDeposit && (
        <Card className="stack">
          <CardHeader title="Development deposits"><Badge>PRIVATE VALIDATOR</Badge></CardHeader>
          <dl className="kv">
            <dt>Genesis</dt><dd>{data.privateDeposit.genesis}</dd>
            <dt>Deposit address</dt><dd className="wallet-address">{data.privateDeposit.address}</dd>
            <dt>Finalized slot</dt><dd>{data.privateDeposit.slot}</dd>
            <dt>SOL (lamports)</dt><dd>{data.privateDeposit.lamports}</dd>
            <dt>USDC (atomic units)</dt><dd>{data.privateDeposit.usdcAtoms}</dd>
          </dl>
        </Card>
      )}
      {message && (
        <p role="status" className="notice">
          {message}
        </p>
      )}
      {data.watchAddress && mode === "SHADOW" && (
        <Card className="stack">
          <CardHeader title="Jupiter order preview">
            <Button disabled={busy || !data} onClick={() => act("preview")}>
              {busy ? "Working…" : "Build unsigned order"}
            </Button>
          </CardHeader>
          <Note>1 USDC → wrapped SOL · mainnet route inspection</Note>
          {p ? (
            <dl className="kv">
              <dt>Status</dt>
              <dd>{p.status}</dd>
              <dt>Order result</dt>
              <dd>{p.reason}</dd>
              {p.minimumOut && (
                <>
                  <dt>Minimum output (lamports)</dt>
                  <dd>{p.minimumOut}</dd>
                  <dt>Message version</dt>
                  <dd>{p.version}</dd>
                  <dt>Order request ID</dt>
                  <dd>{p.requestId}</dd>
                  <dt>Message SHA-256</dt>
                  <dd>{p.messageHash}</dd>
                </>
              )}
            </dl>
          ) : (
            <Empty>No Shadow preview recorded.</Empty>
          )}
        </Card>
      )}
      {data.watchAddress && <Card className="stack">
        <CardHeader title="Local execution receipts">
          <Badge>LOCAL CLUSTER</Badge>
        </CardHeader>
        {data?.localExecutions?.length ? (
          <div className="tablewrap">
            <table>
              <thead>
                <tr>
                  {[
                    "Intent",
                    "State",
                    "Input spent (raw)",
                    "Output received (raw)",
                    "Fee (lamports)",
                  ].map((x) => (
                    <th key={x}>{x}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {data.localExecutions.map((e) => (
                  <tr key={e.id}>
                    <td title={e.signature}>{e.id.slice(0, 8)}</td>
                    <td>{e.state}</td>
                    <td>{e.spent ?? "—"}</td>
                    <td>{e.received ?? "—"}</td>
                    <td>{e.fee ?? "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <Empty>No local execution recorded in this database.</Empty>
        )}
      </Card>}
    </div>
  );
}
