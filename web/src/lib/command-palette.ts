// Pure helpers behind the ⌘K command palette, kept free of React so the
// ranking can be unit-tested.

export type PaletteGroup = "actions" | "agents" | "groups" | "mcp" | "sessions" | "admin";

export interface PaletteItem {
  id: string;
  group: PaletteGroup;
  label: string;
  /** Secondary text shown muted next to the label (description, path…). */
  hint?: string;
  /** Extra words that should match the query but are not displayed. */
  keywords?: string[];
}

export const PALETTE_GROUP_ORDER: PaletteGroup[] = ["actions", "agents", "groups", "mcp", "sessions", "admin"];

function normalize(s: string): string {
  return s
    .toLowerCase()
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "");
}

/**
 * scorePaletteItem returns how well an item matches the query, or -1 when it
 * does not match. Every whitespace-separated token must appear in the label,
 * hint or keywords. Label prefix matches rank first, then word-start matches,
 * then plain substring matches.
 */
export function scorePaletteItem(item: PaletteItem, query: string): number {
  const q = normalize(query.trim());
  if (!q) return 1;
  const label = normalize(item.label);
  const haystack = [label, normalize(item.hint || ""), ...(item.keywords || []).map(normalize)].join(" ");
  const tokens = q.split(/\s+/).filter(Boolean);
  if (!tokens.every((tok) => haystack.includes(tok))) return -1;

  let score = 10;
  if (label.startsWith(q)) score += 100;
  else if (label.split(/[\s\-_/.]+/).some((w) => w.startsWith(tokens[0]))) score += 50;
  else if (label.includes(tokens[0])) score += 20;
  // Shorter labels are usually the more specific hit.
  score -= Math.min(label.length, 40) / 10;
  return score;
}

/**
 * filterPaletteItems keeps the matching items, ranked by score, grouped in
 * PALETTE_GROUP_ORDER, with at most `perGroup` entries per group.
 */
export function filterPaletteItems(items: PaletteItem[], query: string, perGroup = 6): PaletteItem[] {
  const scored = items
    .map((item, index) => ({ item, index, score: scorePaletteItem(item, query) }))
    .filter((s) => s.score >= 0);

  const out: PaletteItem[] = [];
  for (const group of PALETTE_GROUP_ORDER) {
    const inGroup = scored
      .filter((s) => s.item.group === group)
      .sort((a, b) => b.score - a.score || a.index - b.index)
      .slice(0, perGroup)
      .map((s) => s.item);
    out.push(...inGroup);
  }
  return out;
}
