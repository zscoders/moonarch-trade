import { cookies } from "next/headers";
import { backendFetch, base, capability } from "../backend";

const sessionName = "moonarch_identity";
const nonceName = "moonarch_challenge";
async function wallet(req: Request, write: boolean) {
  const host = req.headers.get("host");
  const publicOrigin = process.env.MOONARCH_PUBLIC_ORIGIN || new URL(req.url).protocol + "//" + host;
  const origin = write ? req.headers.get("origin") : publicOrigin;
  let url: URL;
  try {
    url = new URL(origin || "");
  } catch {
    return Response.json({ code: "ORIGIN_REQUIRED" }, { status: 403 });
  }
  if (
    url.origin !== publicOrigin ||
    url.host !== host ||
    !["http:", "https:"].includes(url.protocol) ||
    url.origin !== origin ||
    (write && !req.headers.get("content-type")?.startsWith("application/json"))
  ) {
    return Response.json({ code: "INVALID_WALLET_ORIGIN" }, { status: 403 });
  }
  try {
    const key = await capability();
    if (!key) throw Error();
    const jar = await cookies();
    const cookie = {
      httpOnly: true,
      sameSite: "strict" as const,
      secure: url.protocol === "https:",
      path: "/api/wallet",
    };
    const payload = write ? await req.json() : null;
    if (
      write &&
      payload.action === "verify" &&
      (!payload.id || jar.get(nonceName)?.value !== payload.id)
    )
      return Response.json({ code: "CHALLENGE_MISMATCH" }, { status: 401 });
    const query = new URL(req.url).searchParams;
    const balances = !write && query.get("view") === "balances";
    const api = new URL(balances ? "/v1/wallet/balances" : "/v1/wallet", base());
    if (!write) api.searchParams.set("mode", query.get("mode") || "PAPER");
    if (balances) api.searchParams.set("page", query.get("page") || "1");
    const r = await backendFetch(api, {
      method: write ? "POST" : "GET",
      headers: {
        "content-type": "application/json",
        "X-Moonarch-Control": key,
        "X-Wallet-Origin": url.origin,
        "X-Wallet-Session": jar.get(sessionName)?.value || "",
      },
      body: write ? JSON.stringify(payload) : undefined,
      cache: "no-store",
      signal: AbortSignal.timeout(["next-phantom", "vault-controls", "register-vault"].includes(payload?.action) ? 20000 : 7000),
    });
    if (!r.ok)
      return Response.json(
        {
          code:
            r.status === 401 ? "LOGIN_PROOF_REJECTED" : "WALLET_REQUEST_FAILED",
        },
        { status: r.status },
      );
    const body = await r.json();
    if (write && payload.action === "challenge")
      jar.set(nonceName, body.id, { ...cookie, maxAge: 180 });
    if (write && payload.action === "verify") {
      jar.set(sessionName, body.session, { ...cookie, maxAge: 1800 });
      jar.set(nonceName, "", { ...cookie, maxAge: 0 });
      return Response.json({ verified: true });
    }
    if (write && payload.action === "logout") {
      jar.set(sessionName, "", { ...cookie, maxAge: 0 });
      jar.set(nonceName, "", { ...cookie, maxAge: 0 });
    }
    return Response.json(body, { headers: { "Cache-Control": "no-store" } });
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "WALLET_UNAVAILABLE" }, { status: 503 });
  }
}
export const GET = (req: Request) => wallet(req, false);
export const POST = (req: Request) => wallet(req, true);
