import type { NextConfig } from "next";

const apiOrigin = process.env.CIP_API_INTERNAL_BASE_URL?.trim() || "http://127.0.0.1:8080";
const parsedApiOrigin = new URL(apiOrigin);

if (
  (parsedApiOrigin.protocol !== "http:" && parsedApiOrigin.protocol !== "https:") ||
  parsedApiOrigin.username ||
  parsedApiOrigin.password ||
  parsedApiOrigin.pathname !== "/" ||
  parsedApiOrigin.search ||
  parsedApiOrigin.hash
) {
  throw new Error("CIP_API_INTERNAL_BASE_URL must be an HTTP(S) origin without credentials, path, query, or fragment");
}

const nextConfig: NextConfig = {
  poweredByHeader: false,
  async rewrites() {
    return [
      {
        source: "/api/backend/:path*",
        destination: `${parsedApiOrigin.origin}/:path*`,
      },
    ];
  },
};

export default nextConfig;
