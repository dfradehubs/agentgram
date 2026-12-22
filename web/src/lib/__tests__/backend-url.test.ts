import { describe, expect, it } from "vitest";
import { backendUrl } from "../backend-url";

const base = "http://api:8080";

describe("backendUrl", () => {
  it("builds the URL for normal segments", () => {
    expect(backendUrl("/auth", ["github", "callback"], base)?.toString()).toBe(
      "http://api:8080/auth/github/callback",
    );
    // Same URL the proxy built before the fix.
    expect(backendUrl("/api", ["agents", "a@b.com"], base)?.pathname).toBe("/api/agents/a@b.com");
  });

  it.each([
    [["../metrics"]], // /auth/..%2fmetrics, decoded by Next.js
    [[".."]],
    [["."]],
    [["..", "swagger", "doc.json"]],
    [["..\\metrics"]],
    [["a/b"]],
    [[""]],
    [["%2f..%2fmetrics"]], // double encoded
    [["x?y"]],
  ])("rejects %j", (segments) => {
    expect(backendUrl("/auth", segments, base)).toBeNull();
  });
});
