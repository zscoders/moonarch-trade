import { NextRequest, NextResponse } from "next/server";
import { isStage, type Stage } from "./app/navigation";

const legacyActivity = new Map<string, Stage>([
  ["/token-radar", "scanning"],
  ["/token-intelligence", "rejected"],
  ["/positions", "active"],
  ["/trade-journal", "closed"],
]);

export async function proxy(request: NextRequest) {
  const url = request.nextUrl.clone();
  const token = request.cookies.get("moonarch_operator")?.value ?? "";
  let signedIn = false;
  let operator = false;
  let unavailable = false;
  if (/^[\w-]{43}$/.test(token)) {
    try {
      const base = process.env.MOONARCH_API_URL || "http://127.0.0.1:8180";
      const response = await fetch(new URL("/v1/auth/session", base), {
        headers: { Cookie: "moonarch_operator=" + token }, cache: "no-store",
        signal: AbortSignal.timeout(3000),
      });
      unavailable = !response.ok;
      const account = response.ok ? await response.json() : null;
      signedIn = account?.authenticated === true;
      operator = account?.operator === true;
    } catch {
      unavailable = true;
    }
  }
  if (!signedIn) {
    const next = url.pathname + url.search;
    const params = new URLSearchParams({ next });
    if (unavailable) params.set("error", "unavailable");
    url.pathname = "/login";
    url.search = params.toString();
    return NextResponse.redirect(url, { headers: { "Cache-Control": "no-store" } });
  }
  if (!operator && url.pathname !== "/wallet") {
    url.pathname = "/wallet";
    url.search = "";
    return NextResponse.redirect(url, { headers: { "Cache-Control": "no-store" } });
  }
  const stage = url.searchParams.get("stage");
  let destinationStage = legacyActivity.get(url.pathname);
  if (url.pathname === "/auto-trade") {
    if (url.searchParams.get("view") === "research") {
      url.pathname = "/research-lab";
      url.searchParams.delete("stage");
    } else if (isStage(stage)) {
      destinationStage = stage;
    } else {
      return NextResponse.next();
    }
    url.searchParams.delete("view");
  } else if (url.pathname === "/token-intelligence" && stage === "candidates") {
    destinationStage = stage;
  } else if (!destinationStage) {
    return NextResponse.next();
  }
  if (destinationStage) {
    url.pathname = "/trading-activity";
    if (destinationStage === "scanning") url.searchParams.delete("stage");
    else url.searchParams.set("stage", destinationStage);
  }
  return NextResponse.redirect(url, { headers: { "Cache-Control": "no-store" } });
}

export const config = {
  matcher: ["/((?!api/|_next/|brand/|favicon\\.ico|login$).*)"],
};
