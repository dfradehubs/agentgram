"use client";

import { memo, useState, useCallback, useMemo } from "react";
import type { ToolCall } from "@/lib/types";
import { Badge } from "@/components/ui/badge";
import { Check, ChevronDown, ChevronRight, Loader2, Wrench, BarChart2, Sparkles, XCircle } from "lucide-react";
import { useT } from "@/lib/i18n";
import { detectChartData } from "@/lib/chart-detection";
import type { ChartData } from "@/lib/types";
import { ChartBlock } from "./ChartBlock";

// argsPreview renders the call arguments as one compact line
// (`index=logs-x query="error"`), for the collapsed tool-call header.
export function argsPreview(raw: string, max = 90): string {
  if (!raw) return "";
  try {
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      const parts = Object.entries(parsed).map(([k, v]) => {
        const val = typeof v === "string" ? (/\s/.test(v) ? JSON.stringify(v) : v) : JSON.stringify(v);
        return `${k}=${val}`;
      });
      const line = parts.join(" ");
      return line.length > max ? line.slice(0, max - 1) + "…" : line;
    }
  } catch {
    // not JSON: fall through
  }
  const flat = raw.replace(/\s+/g, " ").trim();
  return flat.length > max ? flat.slice(0, max - 1) + "…" : flat;
}

// isErrorResult recognises the error envelopes tools and the gateway return.
function isErrorResult(raw?: string): boolean {
  if (!raw) return false;
  try {
    const parsed = JSON.parse(raw);
    return !!(parsed && typeof parsed === "object" && (parsed.isError === true || parsed.error));
  } catch {
    return /^(error|denied)\b/i.test(raw.trim());
  }
}

function formatContent(raw: string): string {
  try {
    const parsed = JSON.parse(raw);
    return JSON.stringify(parsed, null, 2);
  } catch {
    return raw;
  }
}

export const ToolCallBlock = memo(function ToolCallBlock({
  toolCall,
  serverLabel,
}: {
  toolCall: ToolCall;
  serverLabel?: string;
}) {
  const [isExpanded, setIsExpanded] = useState(false);
  const [chartData, setChartData] = useState<ChartData | null>(null);
  const [showChart, setShowChart] = useState(false);
  const [isExtractingChart, setIsExtractingChart] = useState(false);
  const [extractError, setExtractError] = useState<string | null>(null);
  const t = useT();
  const preview = useMemo(() => argsPreview(toolCall.args), [toolCall.args]);
  const failed = toolCall.isComplete && isErrorResult(toolCall.result);

  // Detect chartable data from the result (heuristic, instant, memoized)
  const detectedChart = useMemo(
    () => toolCall.result ? detectChartData(toolCall.result) : null,
    [toolCall.result]
  );

  const handleShowChart = useCallback(() => {
    if (detectedChart) {
      setChartData(detectedChart);
      setShowChart(true);
    }
  }, [detectedChart]);

  const handleExtractChart = useCallback(async () => {
    if (!toolCall.result) return;
    setIsExtractingChart(true);
    setExtractError(null);
    try {
      const resp = await fetch("/api/chart/extract", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ data: toolCall.result }),
      });
      if (resp.status === 501) {
        setExtractError("Chart extraction not configured");
        return;
      }
      if (!resp.ok) {
        setExtractError("Error extracting chart");
        return;
      }
      const body = await resp.json();
      if (body.chart) {
        setChartData(body.chart);
        setShowChart(true);
      } else {
        setExtractError("Could not extract chartable data");
      }
    } catch {
      setExtractError("Connection error");
    } finally {
      setIsExtractingChart(false);
    }
  }, [toolCall.result]);

  return (
    <div data-testid="tool-call" className="overflow-hidden rounded-lg border bg-card text-xs shadow-[0_1px_2px_rgb(15_23_42/0.04)]">
      <button
        onClick={() => setIsExpanded(!isExpanded)}
        aria-expanded={isExpanded}
        className="flex w-full items-center gap-2 px-3 py-2 text-left transition-colors hover:bg-muted/50"
      >
        {isExpanded ? (
          <ChevronDown className="h-3 w-3 shrink-0 text-muted-foreground" />
        ) : (
          <ChevronRight className="h-3 w-3 shrink-0 text-muted-foreground" />
        )}
        <Wrench className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        <span className="shrink-0 font-semibold text-foreground">{toolCall.toolName}</span>
        {serverLabel && (
          <Badge variant="outline" className="h-4 shrink-0 px-1.5 text-[10px] font-normal">
            {serverLabel}
          </Badge>
        )}
        {preview && <code className="min-w-0 truncate font-mono text-[11px] text-muted-foreground">{preview}</code>}
        <span className="ml-auto flex shrink-0 items-center gap-1 pl-2">
          {!toolCall.isComplete ? (
            <span className="flex items-center gap-1 text-muted-foreground">
              <Loader2 className="h-3 w-3 animate-spin" />
              {t("tool.running")}
            </span>
          ) : failed ? (
            <span className="flex items-center gap-1 font-medium text-destructive">
              <XCircle className="h-3 w-3" />
              {t("tool.failed")}
            </span>
          ) : (
            <span className="flex items-center gap-1 font-medium text-success">
              <Check className="h-3 w-3" />
              {t("tool.done")}
            </span>
          )}
        </span>
      </button>
      {isExpanded && (
        <div className="border-t bg-muted/30 px-3 py-2.5">
          {toolCall.args && (
            <div className="mb-2">
              <span className="text-[10.5px] font-semibold uppercase tracking-wider text-muted-foreground">{t("tool.arguments")}</span>
              <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-md border bg-card p-2 font-mono text-[11px]">
                {formatContent(toolCall.args)}
              </pre>
            </div>
          )}
          {toolCall.result && (
            <div>
              <span className="text-[10.5px] font-semibold uppercase tracking-wider text-muted-foreground">{t("tool.result")}</span>
              <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-md border bg-card p-2 font-mono text-[11px]">
                {formatContent(toolCall.result)}
              </pre>
            </div>
          )}
          {/* Chart buttons */}
          {toolCall.isComplete && toolCall.result && !showChart && (
            <div className="mt-2 flex items-center gap-2">
              {detectedChart && (
                <button
                  onClick={handleShowChart}
                  className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-[11px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                >
                  <BarChart2 className="h-3 w-3" />
                  View as chart
                </button>
              )}
              {!detectedChart && (
                <button
                  onClick={handleExtractChart}
                  disabled={isExtractingChart}
                  className="flex items-center gap-1.5 rounded-md border border-dashed px-2 py-1 text-[11px] text-muted-foreground transition-colors hover:bg-accent hover:text-foreground disabled:opacity-50"
                >
                  {isExtractingChart ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <Sparkles className="h-3 w-3" />
                  )}
                  Generate chart with AI
                </button>
              )}
              {extractError && (
                <span className="text-[10px] text-muted-foreground">{extractError}</span>
              )}
            </div>
          )}
          {/* Rendered chart */}
          {showChart && chartData && (
            <div className="mt-2">
              <ChartBlock chart={chartData} />
            </div>
          )}
        </div>
      )}
    </div>
  );
});
