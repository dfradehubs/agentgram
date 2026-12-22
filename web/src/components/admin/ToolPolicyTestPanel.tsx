"use client";

import { useState } from "react";
import type { MCPToolPolicy, MCPToolPolicyEvaluateResult } from "@/lib/types";
import { evaluateMCPToolPolicy } from "@/lib/api";
import { parseArgumentsJSON, serializePolicy } from "@/lib/tool-policy";
import { Button } from "@/components/ui/button";
import { useT } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { CheckCircle2, Loader2, Play, XCircle } from "lucide-react";
import { TagInput } from "./TagInput";

interface ToolPolicyTestPanelProps {
  serverId: string;
  /** The policy as currently edited (unsaved); sent with the request. */
  policy: MCPToolPolicy;
}

const fieldCls =
  "h-8 w-full rounded-md border border-input bg-card px-2.5 text-[13px] outline-none focus:border-ring focus:ring-[3px] focus:ring-ring/15";

// ToolPolicyTestPanel dry-runs a tool call against the edited policy via the
// evaluate endpoint. Nothing is called upstream.
export function ToolPolicyTestPanel({ serverId, policy }: ToolPolicyTestPanelProps) {
  const t = useT();
  const [tool, setTool] = useState("");
  const [args, setArgs] = useState("{\n  \n}");
  const [email, setEmail] = useState("");
  const [groups, setGroups] = useState<string[]>([]);
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<MCPToolPolicyEvaluateResult | null>(null);
  const [error, setError] = useState<string | null>(null);

  const parsed = parseArgumentsJSON(args);

  const run = async () => {
    if (!tool.trim() || !parsed.ok) return;
    setRunning(true);
    setError(null);
    setResult(null);
    try {
      const res = await evaluateMCPToolPolicy(serverId, {
        tool: tool.trim(),
        arguments: parsed.value,
        email: email.trim(),
        groups,
        tool_policy: serializePolicy(policy),
      });
      setResult(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("policy.test.failed"));
    } finally {
      setRunning(false);
    }
  };

  return (
    <div className="space-y-3" data-testid="policy-test-panel">
      <p className="text-xs text-muted-foreground">{t("policy.test.hint")}</p>
      <div className="grid gap-3 md:grid-cols-2">
        <div className="space-y-3">
          <div>
            <label htmlFor="policy-test-tool" className="mb-1 block text-[13px] font-medium">{t("policy.test.tool")}</label>
            <input
              id="policy-test-tool"
              className={cn(fieldCls, "font-mono")}
              value={tool}
              onChange={(e) => setTool(e.target.value)}
              placeholder="search_logs"
            />
          </div>
          <div>
            <label htmlFor="policy-test-email" className="mb-1 block text-[13px] font-medium">{t("policy.test.email")}</label>
            <input
              id="policy-test-email"
              type="email"
              className={fieldCls}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder="user@example.com"
            />
          </div>
          <TagInput label={t("policy.groups")} values={groups} onChange={setGroups} placeholder={t("policy.groupNames")} />
        </div>
        <div>
          <label htmlFor="policy-test-args" className="mb-1 block text-[13px] font-medium">{t("policy.test.arguments")}</label>
          <textarea
            id="policy-test-args"
            rows={7}
            spellCheck={false}
            aria-invalid={!parsed.ok}
            className={cn(
              "w-full rounded-md border border-input bg-card px-2.5 py-1.5 font-mono text-[12.5px] outline-none focus:border-ring focus:ring-[3px] focus:ring-ring/15",
              !parsed.ok && "border-destructive focus:border-destructive",
            )}
            value={args}
            onChange={(e) => setArgs(e.target.value)}
          />
          {!parsed.ok && <p className="mt-1 text-[11.5px] text-destructive">{parsed.error}</p>}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <Button type="button" size="sm" onClick={run} disabled={running || !tool.trim() || !parsed.ok}>
          {running ? <Loader2 className="mr-1 h-3.5 w-3.5 animate-spin" /> : <Play className="mr-1 h-3.5 w-3.5" />}
          {t("policy.test.run")}
        </Button>
        {result && (
          <div
            role="status"
            data-testid="policy-test-result"
            className={cn(
              "flex min-w-0 flex-1 items-start gap-2 rounded-md border px-3 py-2 text-[13px]",
              result.allowed
                ? "border-success/30 bg-success/10 text-success"
                : "border-destructive/30 bg-destructive/10 text-destructive",
            )}
          >
            {result.allowed ? <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" /> : <XCircle className="mt-0.5 h-4 w-4 shrink-0" />}
            <div className="min-w-0">
              <span className="font-semibold">{result.allowed ? t("policy.test.allowed") : t("policy.test.denied")}</span>
              <span className="ml-2 text-foreground/80">
                {result.rule === null || result.rule === undefined
                  ? t("policy.test.noRule")
                  : t("policy.test.byRule", { n: result.rule })}
              </span>
              {result.reason && <p className="mt-0.5 break-words text-foreground/80">{result.reason}</p>}
              {result.message && result.message !== result.reason && (
                <p className="mt-0.5 break-words text-foreground/80">“{result.message}”</p>
              )}
            </div>
          </div>
        )}
        {error && (
          <p role="alert" className="text-[13px] text-destructive">
            {t("policy.test.failed")}: {error}
          </p>
        )}
      </div>
    </div>
  );
}
