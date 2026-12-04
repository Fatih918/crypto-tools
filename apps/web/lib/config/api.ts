// Browser requests stay same-origin; Next.js proxies this path to the private Go API origin.
export function getApiBaseUrl(): string {
  return "/api/backend";
}
