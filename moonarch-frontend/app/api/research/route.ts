import { backendFetch, base } from "../backend";

export async function GET(request: Request) {
  const query = new URL(request.url).searchParams;
  const mode = query.get("mode") ?? "PAPER";
  if (mode !== "PAPER" && mode !== "SHADOW")
    return Response.json({ code: "UNSUPPORTED_MODE" }, { status: 403 });
  const api = new URL("/v1/research", base());
  api.searchParams.set("mode", mode);
  if (query.has("run")) api.searchParams.set("run", query.get("run")!);
  try {
    const result = await backendFetch(api, {
      cache: "no-store",
      signal: AbortSignal.timeout(5000),
    });
    return new Response(result.body, {
      status: result.status,
      headers: {
        "Cache-Control": "no-store",
        "Content-Type": "application/json",
      },
    });
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "RESEARCH_OFFLINE" }, { status: 503 });
  }
}
