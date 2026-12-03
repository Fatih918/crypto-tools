const DEFAULT_API_BASE_URL = "http://127.0.0.1:8080";

export function getApiBaseUrl(): string {
  const configured = process.env.NEXT_PUBLIC_CIP_API_BASE_URL?.trim();
  const candidate = configured || DEFAULT_API_BASE_URL;

  let parsed: URL;
  try {
    parsed = new URL(candidate);
  } catch {
    throw new Error("NEXT_PUBLIC_CIP_API_BASE_URL must be a valid absolute URL");
  }

  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error("NEXT_PUBLIC_CIP_API_BASE_URL must use HTTP or HTTPS");
  }

  if (parsed.username || parsed.password || parsed.search || parsed.hash) {
    throw new Error("NEXT_PUBLIC_CIP_API_BASE_URL must not contain credentials, query, or fragment");
  }

  return parsed.toString().replace(/\/$/, "");
}
