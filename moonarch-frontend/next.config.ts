import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  async rewrites() {
    const api = process.env.MOONARCH_API_URL || "http://127.0.0.1:8180";
    return [
      {
        source: "/api/paper-agents/swaps",
        destination: new URL("/v1/paper-agents/swaps", api).href,
      },
      {
        source: "/api/paper-agents/socket",
        destination: new URL("/v1/paper-agents/socket", api).href,
      },
    ];
  },
  output: "standalone",
  experimental: {
    agentFeedback: true,
  },
  cacheComponents: true,
  partialPrefetching: true,
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
