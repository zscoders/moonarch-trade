import { cookies } from "next/headers";
import { readFile } from "node:fs/promises";

export const base = () => process.env.MOONARCH_API_URL || "http://127.0.0.1:8180";
export const operatorCookie = "moonarch_operator";

export async function operatorToken() {
  return (await cookies()).get(operatorCookie)?.value ?? "";
}

export async function backendFetch(url: URL, options: RequestInit) {
  const token = await operatorToken();
  const headers = new Headers(options.headers);
  if (/^[\w-]{43}$/.test(token)) headers.set("Cookie", operatorCookie + "=" + token);
  const response = await fetch(url, { ...options, headers, redirect: "error" });
  if (response.status === 401) {
    throw Response.json({ code: "LOGIN_REQUIRED" }, { status: 401, headers: { "Cache-Control": "no-store" } });
  }
  return response;
}

export async function capability() {
  if (process.env.MOONARCH_CONTROL_TOKEN)
    return process.env.MOONARCH_CONTROL_TOKEN;
  const file = process.env.MOONARCH_CONTROL_TOKEN_FILE;
  return file ? (await readFile(file, "utf8")).trim() : "";
}

export async function selected(mode: string | null, id: string | null) {
  if (!id || (mode !== "PAPER" && mode !== "SHADOW")) return false;
  const r = await backendFetch(
    new URL("/v1/auto-trade/session?mode=" + mode, base()),
    { cache: "no-store", signal: AbortSignal.timeout(3000) },
  );
  if (!r.ok) throw Error("Session unavailable");
  return (await r.json()).sessionId === id;
}
