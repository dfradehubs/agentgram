import { describe, expect, it } from "vitest";
import { sparklinePaths } from "../observability/StatsCards";

describe("sparklinePaths", () => {
  it("needs at least two points", () => {
    expect(sparklinePaths([], 100, 20)).toEqual({ line: "", area: "" });
    expect(sparklinePaths([5], 100, 20)).toEqual({ line: "", area: "" });
  });

  it("spans the width and keeps the max at the top", () => {
    const { line, area } = sparklinePaths([0, 10], 100, 20);
    expect(line).toBe("M0.0,18.0 L100.0,2.0");
    expect(area).toBe("M0.0,18.0 L100.0,2.0 L100,20 L0,20 Z");
  });

  it("draws a flat series without dividing by zero", () => {
    expect(sparklinePaths([3, 3, 3], 100, 20).line).not.toMatch(/NaN|Infinity/);
  });
});
