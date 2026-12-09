import { type NextRequest } from "next/server";
import { base, operatorCookie } from "../../backend";

async function auth(request: NextRequest, context: RouteContext<"/api/auth/[...action]">) {
  const path = (await context.params).action.join("/");
  const paths = request.method === "POST" ? ["logout"] : ["session", "google", "google/callback"];
  if (!paths.includes(path)) return new Response(null, { status: 404 });

  const url = new URL("/v1/auth/" + path, base());
  url.search = request.nextUrl.search;
  const headers = new Headers();
  const allowed = [operatorCookie, "moonarch_google_flow"];
  headers.set("Cookie", allowed.flatMap(name => {
    const cookie = request.cookies.get(name);
    return cookie && /^[A-Za-z0-9_=-]+$/.test(cookie.value) ? [name + "=" + cookie.value] : [];
  }).join("; "));
  const origin = request.headers.get("origin");
  if (origin) headers.set("Origin", origin);
  try {
    const upstream = await fetch(url, {
      method: request.method, headers, redirect: "manual", cache: "no-store",
      signal: AbortSignal.timeout(6500),
    });
    const out = new Headers({ "Cache-Control": "no-store", "Referrer-Policy": "no-referrer" });
    for (const name of ["Location", "Content-Type"]) {
      const value = upstream.headers.get(name);
      if (value) out.set(name, value);
    }
    for (const cookie of upstream.headers.getSetCookie()) out.append("Set-Cookie", cookie);
    if (path === "logout" && upstream.status === 303) {
      for (const name of ["moonarch_identity", "moonarch_challenge"]) {
        out.append("Set-Cookie", name + "=; Path=/api/wallet; Max-Age=0; HttpOnly; SameSite=Strict");
      }
    }
    return new Response(upstream.body, { status: upstream.status, headers: out });
  } catch {
    return Response.json({ code: "AUTH_UNAVAILABLE" }, { status: 503, headers: { "Cache-Control": "no-store" } });
  }
}

export const GET = auth;
export const POST = auth;
