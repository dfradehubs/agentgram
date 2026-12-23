"use client";

import { cn } from "@/lib/utils";

export interface StatCard {
  label: string;
  value: string | number;
  subValue?: string;
  trend?: "up" | "down" | "neutral";
  /** Values over the selected range, oldest first, drawn as a sparkline. */
  spark?: number[];
  /** Colour of the sparkline: accent by default, red for error metrics. */
  tone?: "accent" | "danger";
}

interface StatsCardsProps {
  cards: StatCard[];
}

/**
 * Builds the SVG path of a sparkline that fills a w×h box. Returns the line
 * and the closed area under it; empty strings when there are fewer than two
 * points.
 */
export function sparklinePaths(values: number[], w: number, h: number): { line: string; area: string } {
  const pts = values.filter((v) => Number.isFinite(v));
  if (pts.length < 2) return { line: "", area: "" };
  const min = Math.min(...pts);
  const max = Math.max(...pts);
  const span = max - min || 1;
  const pad = 2;
  const step = w / (pts.length - 1);
  const coords = pts.map((v, i) => [i * step, h - pad - ((v - min) / span) * (h - pad * 2)] as const);
  const line = coords.map(([x, y], i) => `${i ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
  const area = `${line} L${w},${h} L0,${h} Z`;
  return { line, area };
}

function Sparkline({ values, tone = "accent" }: { values: number[]; tone?: "accent" | "danger" }) {
  const { line, area } = sparklinePaths(values, 120, 32);
  if (!line) return null;
  const color = tone === "danger" ? "var(--destructive)" : "var(--primary)";
  return (
    <svg viewBox="0 0 120 32" preserveAspectRatio="none" className="h-8 w-full" aria-hidden="true">
      <path d={area} fill={color} opacity={0.08} />
      <path d={line} fill="none" stroke={color} strokeWidth={1.5} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  );
}

// StatsCards is the observability KPI strip: label, value, optional
// sub-value and a sparkline of the metric over the selected range.
export function StatsCards({ cards }: StatsCardsProps) {
  return (
    <div className="grid grid-cols-[repeat(auto-fit,minmax(190px,1fr))] gap-3" data-testid="kpi-strip">
      {cards.map((card) => (
        <div key={card.label} className="flex flex-col rounded-lg border bg-card px-4 pb-2 pt-3 shadow-[0_1px_2px_rgb(15_23_42/0.04)]">
          <p className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{card.label}</p>
          <div className="mt-1 flex items-baseline gap-2">
            <p className={cn("text-[22px] font-semibold tabular-nums leading-tight", card.trend === "up" && "text-destructive")}>
              {card.value}
            </p>
            {card.subValue && <p className="truncate text-[11.5px] text-muted-foreground">{card.subValue}</p>}
          </div>
          <div className="mt-auto pt-1.5">
            {card.spark && card.spark.length > 1 ? (
              <Sparkline values={card.spark} tone={card.tone} />
            ) : (
              <div className="h-8" />
            )}
          </div>
        </div>
      ))}
    </div>
  );
}
