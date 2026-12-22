import { describe, expect, it } from "vitest";
import { filterPaletteItems, scorePaletteItem, type PaletteItem } from "../command-palette";

const items: PaletteItem[] = [
  { id: "admin:/admin/mcp", group: "admin", label: "MCP servers", hint: "/admin/mcp" },
  { id: "mcp:logs", group: "mcp", label: "Logs MCP", hint: "OpenSearch logs" },
  { id: "agent:logs", group: "agents", label: "Log Explorer", hint: "Searches logs" },
  { id: "agent:metrics", group: "agents", label: "Metrics", keywords: ["prometheus"] },
  { id: "action:new", group: "actions", label: "New conversation" },
  { id: "session:1", group: "sessions", label: "Débug del índice" },
];

describe("scorePaletteItem", () => {
  it("returns -1 when a token is missing", () => {
    expect(scorePaletteItem(items[3], "logs")).toBe(-1);
  });

  it("matches hidden keywords", () => {
    expect(scorePaletteItem(items[3], "prometheus")).toBeGreaterThan(0);
  });

  it("ranks label prefix above word start above substring", () => {
    const prefix = scorePaletteItem({ id: "a", group: "agents", label: "logs agent" }, "log");
    const word = scorePaletteItem({ id: "b", group: "agents", label: "team logs" }, "log");
    const sub = scorePaletteItem({ id: "c", group: "agents", label: "catalogs" }, "log");
    expect(prefix).toBeGreaterThan(word);
    expect(word).toBeGreaterThan(sub);
  });

  it("ignores case and accents", () => {
    expect(scorePaletteItem(items[5], "DEBUG INDICE")).toBeGreaterThan(0);
  });
});

describe("filterPaletteItems", () => {
  it("keeps every item, in group order, for an empty query", () => {
    const out = filterPaletteItems(items, "");
    expect(out.map((i) => i.group)).toEqual(["actions", "agents", "agents", "mcp", "sessions", "admin"]);
  });

  it("filters across groups and keeps the group order", () => {
    const out = filterPaletteItems(items, "log");
    expect(out.map((i) => i.id)).toEqual(["agent:logs", "mcp:logs"]);
  });

  it("requires every token to match", () => {
    expect(filterPaletteItems(items, "mcp servers").map((i) => i.id)).toEqual(["admin:/admin/mcp"]);
    expect(filterPaletteItems(items, "mcp nothing")).toEqual([]);
  });

  it("caps the number of results per group", () => {
    const many = Array.from({ length: 10 }, (_, i): PaletteItem => ({ id: `a${i}`, group: "agents", label: `agent ${i}` }));
    expect(filterPaletteItems(many, "agent", 3)).toHaveLength(3);
  });
});
