import { readFile } from "node:fs/promises";
export const base = () =>
  process.env.MOONARCH_API_URL || "http://127.0.0.1:8180";
export async function capability() {
  if (process.env.MOONARCH_CONTROL_TOKEN)
    return process.env.MOONARCH_CONTROL_TOKEN;
  const file = process.env.MOONARCH_CONTROL_TOKEN_FILE;
  return file ? (await readFile(file, "utf8")).trim() : "";
}
export async function selected(mode: string | null, id: string | null) {
  if (!id || (mode !== "PAPER" && mode !== "SHADOW")) return false;
  const r = await fetch(
    new URL("/v1/auto-trade/session?mode=" + mode, base()),
    { cache: "no-store", signal: AbortSignal.timeout(3000) },
  );
  if (!r.ok) throw Error("Session unavailable");
  return (await r.json()).sessionId === id;
}
