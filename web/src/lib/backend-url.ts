/**
 * Builds the backend URL for a catch-all proxy route, or null when the path
 * would leave `prefix`.
 *
 * Next.js hands catch-all segments over already decoded, so `/auth/..%2fmetrics`
 * arrives as the segment `../metrics`. Joined and resolved by `new URL` it
 * becomes `/metrics`, while Istio, which sees the encoded path, matched it as a
 * public `/auth/*` route and skipped login.
 */
export function backendUrl(prefix: string, segments: string[], base: string): URL | null {
  for (const s of segments) {
    // % blocks double encoding (%252f); ? and # would cut the path short.
    if (s === "" || s === "." || s === ".." || /[/\\%?#]/.test(s)) return null;
  }
  const url = new URL(`${prefix}/${segments.join("/")}`, base);
  return url.pathname.startsWith(`${prefix}/`) ? url : null;
}
