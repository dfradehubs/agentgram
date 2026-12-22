"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { Pencil, ShieldCheck } from "lucide-react";
import type { AdminMCPServer } from "@/lib/types";
import { getAdminMCPServers } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { AdminTableSkeleton } from "@/components/admin/AdminTableSkeleton";
import { EmptyPanel, PageHeader, Panel, SearchInput } from "@/components/admin/PageHeader";
import { describeCondition, summarizePolicy } from "@/lib/tool-policy";
import { useT } from "@/lib/i18n";
import { cn } from "@/lib/utils";

// Tool policies overview: every MCP server's per-tool rules at a glance,
// with a link into the server form where they are edited and tested.
export default function AdminPoliciesPage() {
  const t = useT();
  const [servers, setServers] = useState<AdminMCPServer[]>([]);
  const [loading, setLoading] = useState(true);
  const [query, setQuery] = useState("");
  const [onlyWithPolicy, setOnlyWithPolicy] = useState(false);

  const load = useCallback(async () => {
    try {
      const data = await getAdminMCPServers();
      setServers(data.sort((a, b) => a.name.localeCompare(b.name)));
    } catch {
      toast.error(t("admin.policies.loadError"));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => { load(); }, [load]);

  const q = query.trim().toLowerCase();
  const visible = servers.filter((s) => {
    const summary = summarizePolicy(s.tool_policy);
    if (onlyWithPolicy && summary.rules === 0 && summary.readOnlySubjects === 0) return false;
    if (!q) return true;
    const ruleText = (s.tool_policy?.rules || []).map((r) => r.pattern).join(" ");
    return [s.id, s.name, ruleText].some((v) => v.toLowerCase().includes(q));
  });

  const totals = servers.reduce(
    (acc, s) => {
      const sum = summarizePolicy(s.tool_policy);
      acc.rules += sum.rules;
      acc.constrained += sum.constrained;
      if (sum.rules > 0 || sum.readOnlySubjects > 0) acc.servers += 1;
      return acc;
    },
    { servers: 0, rules: 0, constrained: 0 },
  );

  return (
    <div>
      <PageHeader
        title={t("nav.admin.policies")}
        description={t("admin.policies.description")}
        actions={
          <>
            <label className="flex h-8 items-center gap-2 rounded-md border border-input bg-card px-2.5 text-[13px]">
              <input type="checkbox" checked={onlyWithPolicy} onChange={(e) => setOnlyWithPolicy(e.target.checked)} className="accent-primary" />
              {t("admin.policies.onlyWithPolicy")}
            </label>
            <SearchInput value={query} onChange={setQuery} placeholder={t("admin.policies.search")} />
          </>
        }
      />

      <div className="mb-4 grid gap-3 sm:grid-cols-3">
        {[
          { label: t("admin.policies.kpiServers"), value: `${totals.servers} / ${servers.length}` },
          { label: t("admin.policies.kpiRules"), value: totals.rules },
          { label: t("admin.policies.kpiConstrained"), value: totals.constrained },
        ].map((kpi) => (
          <Panel key={kpi.label} className="px-4 py-3">
            <p className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{kpi.label}</p>
            <p className="mt-1 text-xl font-semibold tabular-nums">{loading ? "—" : kpi.value}</p>
          </Panel>
        ))}
      </div>

      {loading ? (
        <AdminTableSkeleton columns={4} rows={3} />
      ) : servers.length === 0 ? (
        <Panel>
          <EmptyPanel
            icon={ShieldCheck}
            title={t("admin.policies.emptyTitle")}
            description={t("admin.policies.emptyDescription")}
            action={
              <Button asChild size="sm">
                <Link href="/admin/mcp">{t("admin.policies.goToMcp")}</Link>
              </Button>
            }
          />
        </Panel>
      ) : (
        <Panel className="overflow-x-auto">
          <table className="console-table">
            <thead>
              <tr>
                <th>{t("admin.col.server")}</th>
                <th>{t("policy.rules")}</th>
                <th>{t("policy.readOnly")}</th>
                <th className="text-right">{t("admin.col.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((server) => {
                const policy = server.tool_policy;
                const rules = policy?.rules || [];
                const ro = [...(policy?.read_only_users || []), ...(policy?.read_only_groups || [])];
                return (
                  <tr key={server.id} className="align-top">
                    <td className="w-[240px]">
                      <span className="block font-medium">{server.name}</span>
                      <span className="block font-mono text-[11.5px] text-muted-foreground">{server.id}</span>
                    </td>
                    <td>
                      {rules.length === 0 ? (
                        <span className="text-[12.5px] text-muted-foreground">{t("admin.policies.noRules")}</span>
                      ) : (
                        <ol className="space-y-1">
                          {rules.slice(0, 4).map((rule, i) => {
                            const subjects = [...(rule.users || []), ...(rule.groups || [])];
                            return (
                              <li key={i} className="flex flex-wrap items-center gap-1.5 text-[12.5px]">
                                <span className="w-4 font-mono text-[11px] text-muted-foreground">{i + 1}</span>
                                <span className={cn("pill", rule.effect === "allow" ? "pill-success" : "pill-danger")}>
                                  {rule.effect === "allow" ? t("policy.allow") : t("policy.deny")}
                                </span>
                                <code className="font-mono">{rule.pattern}</code>
                                <span className="text-muted-foreground">
                                  {subjects.length ? `→ ${subjects.slice(0, 2).join(", ")}${subjects.length > 2 ? ` +${subjects.length - 2}` : ""}` : `→ ${t("policy.everyone")}`}
                                </span>
                                {(rule.conditions || []).slice(0, 2).map((c, j) => (
                                  <code key={j} className="rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[11px] text-primary">{describeCondition(c)}</code>
                                ))}
                                {rule.cel?.trim() && <span className="pill pill-info">CEL</span>}
                              </li>
                            );
                          })}
                          {rules.length > 4 && (
                            <li className="pl-6 text-[12px] text-muted-foreground">{t("admin.policies.more", { n: rules.length - 4 })}</li>
                          )}
                        </ol>
                      )}
                    </td>
                    <td className="text-[12.5px]">
                      {ro.length === 0 ? (
                        <span className="text-muted-foreground">—</span>
                      ) : (
                        <div className="flex flex-wrap gap-1">
                          {ro.slice(0, 3).map((s) => (
                            <span key={s} className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">{s}</span>
                          ))}
                          {ro.length > 3 && <span className="text-[11px] text-muted-foreground">+{ro.length - 3}</span>}
                        </div>
                      )}
                    </td>
                    <td className="text-right">
                      <Button asChild variant="outline" size="sm" className="h-7">
                        <Link href={`/admin/mcp?edit=${encodeURIComponent(server.id)}`}>
                          <Pencil className="mr-1 h-3.5 w-3.5" />
                          {t("admin.policies.edit")}
                        </Link>
                      </Button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          {visible.length === 0 && (
            <p className="px-4 py-8 text-center text-[13px] text-muted-foreground">{t("admin.noMatches")}</p>
          )}
        </Panel>
      )}
    </div>
  );
}
