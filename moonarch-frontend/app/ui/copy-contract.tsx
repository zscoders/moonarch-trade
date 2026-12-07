"use client";

import { useEffect, useState } from "react";
import { Icon } from "./icons";

export function CopyContract({ mint, symbol }: { mint: string; symbol?: string }) {
  const [status, setStatus] = useState<"idle" | "copied" | "manual">("idle");
  useEffect(() => {
    if (status !== "copied") return;
    const timer = setTimeout(() => setStatus("idle"), 1800);
    return () => clearTimeout(timer);
  }, [status]);
  if (!mint) return null;
  const label = "Copy contract address for " + (symbol || mint);
  async function copy() {
    try {
      await navigator.clipboard.writeText(mint);
      setStatus("copied");
    } catch {
      setStatus("manual");
    }
  }
  if (status === "manual") return (
    <input className="mint-manual" aria-label={label + " manually"} value={mint}
      readOnly autoFocus onFocus={e => e.currentTarget.select()} onBlur={() => setStatus("idle")} />
  );
  return (
    <button type="button" className="mint-copy" aria-label={status === "copied" ? "Copied contract address" : label}
      title={label + " · " + mint} onClick={copy}>
      <Icon name={status === "copied" ? "check" : "copy"} size={13} />
      <span aria-live="polite">{status === "copied" ? "Copied" : mint.slice(0, 4) + "…" + mint.slice(-4)}</span>
    </button>
  );
}
