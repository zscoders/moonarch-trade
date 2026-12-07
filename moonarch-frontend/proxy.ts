import { NextRequest, NextResponse } from "next/server";
import { stageMenus, type Stage } from "./app/navigation";

export function proxy(request: NextRequest) {
  const url = request.nextUrl.clone();
  const stage = url.searchParams.get("stage");
  if (url.searchParams.get("view") === "research") {
    url.pathname = "/research-lab";
    url.searchParams.delete("stage");
  } else if (stage && Object.hasOwn(stageMenus, stage)) {
    url.pathname = "/" + stageMenus[stage as Stage];
    if (stage !== "candidates") url.searchParams.delete("stage");
  } else {
    return NextResponse.next();
  }
  url.searchParams.delete("view");
  return NextResponse.redirect(url);
}

export const config = {
  matcher: [
    { source: "/auto-trade", has: [{ type: "query", key: "view" }] },
    { source: "/auto-trade", has: [{ type: "query", key: "stage" }] },
  ],
};
