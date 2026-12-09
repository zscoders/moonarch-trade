import { backendFetch, base, capability } from "../backend";

async function integration(request: Request) {
  const write = request.method === "POST";
  try {
    if (write) {
      const origin = request.headers.get("origin");
      const host = request.headers.get("host");
      const url = URL.canParse(origin ?? "") ? new URL(origin!) : null;
      if (!url || url.origin !== origin || url.host !== host ||
          !["http:", "https:"].includes(url.protocol) ||
          !request.headers.get("content-type")?.startsWith("application/json")) {
        return Response.json({ code: "ORIGIN_REQUIRED" }, { status: 403 });
      }
    }
    const key = await capability();
    if (!key) throw Error();
    const response = await backendFetch(new URL("/v1/ai/integration", base()), {
      method: request.method,
      headers: { "Content-Type": "application/json", "X-Moonarch-Control": key },
      body: write ? await request.text() : undefined,
      cache: "no-store",
      signal: AbortSignal.timeout(write ? 56_000 : 5000),
    });
    return new Response(response.body, {
      status: response.status,
      headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "INTEGRATION_UNAVAILABLE" }, { status: 503 });
  }
}

export const GET = integration;
export const POST = integration;
