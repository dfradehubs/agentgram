"use client";

import { useEffect, useState } from "react";
import { getAuthSession, getAuthProviders } from "@/lib/api";
import type { AuthProvider } from "@/lib/api";
import { AgentgramLogo } from "@/components/icons/AgentgramLogo";
import { useT } from "@/lib/i18n";
import { KeyRound, ShieldCheck, Waypoints } from "lucide-react";

export default function LoginPage() {
  const t = useT();
  const [providers, setProviders] = useState<AuthProvider[]>([]);
  const [loading, setLoading] = useState(true);
  const [basicUsername, setBasicUsername] = useState("");
  const [basicPassword, setBasicPassword] = useState("");
  const [basicError, setBasicError] = useState<string | null>(null);
  const [basicLoading, setBasicLoading] = useState(false);

  useEffect(() => {
    // Check if already authenticated
    getAuthSession()
      .then((data) => {
        if (data.authenticated) {
          window.location.href = "/";
          return;
        }
      })
      .catch(() => {});

    // Fetch available providers
    getAuthProviders()
      .then((p) => {
        setProviders(p);

        // Auto-redirect if only one non-basic provider
        const nonBasic = p.filter((prov) => prov.type !== "basic");
        if (nonBasic.length === 1 && p.length === 1) {
          window.location.href = nonBasic[0].login_url;
          return;
        }

        setLoading(false);
      })
      .catch(() => {
        // If providers fail to load, just show empty state
        setLoading(false);
      });
  }, []);

  const handleBasicLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setBasicError(null);
    setBasicLoading(true);
    try {
      const res = await fetch("/auth/basic/login", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username: basicUsername, password: basicPassword }),
        credentials: "include",
      });
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        setBasicError(data.error || t("login.invalid"));
        return;
      }
      window.location.href = "/";
    } catch {
      setBasicError(t("login.connectionError"));
    } finally {
      setBasicLoading(false);
    }
  };

  const nonBasicProviders = providers.filter((p) => p.type !== "basic");
  const basicProvider = providers.find((p) => p.type === "basic");
  const inputCls =
    "w-full rounded-md border border-input bg-card px-3 py-2 text-sm outline-none transition-shadow placeholder:text-muted-foreground focus:border-ring focus:ring-[3px] focus:ring-ring/20";

  return (
    <div className="grid min-h-screen bg-background lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
      {/* Brand panel */}
      <div className="nav-scope dark relative hidden flex-col justify-between overflow-hidden p-10 lg:flex">
        <div className="pointer-events-none absolute -right-32 -top-32 h-96 w-96 rounded-full bg-primary/20 blur-3xl" />
        <div className="flex items-center gap-2.5">
          <span className="flex h-8 w-8 items-center justify-center rounded-md bg-primary text-white">
            <AgentgramLogo className="h-[18px] w-[18px]" />
          </span>
          <span className="text-base font-semibold tracking-tight">Agentgram</span>
        </div>
        <div className="relative max-w-md space-y-8">
          <div className="space-y-3">
            <h2 className="text-3xl font-semibold leading-tight tracking-tight">{t("login.headline")}</h2>
            <p className="text-sm leading-relaxed text-muted-foreground">{t("login.subhead")}</p>
          </div>
          <ul className="space-y-4 text-sm">
            {[
              { icon: Waypoints, key: "login.feature.gateway" as const },
              { icon: ShieldCheck, key: "login.feature.rbac" as const },
              { icon: KeyRound, key: "login.feature.credentials" as const },
            ].map(({ icon: Icon, key }) => (
              <li key={key} className="flex items-start gap-3">
                <span className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-accent text-[#7aa2ff]">
                  <Icon className="h-4 w-4" />
                </span>
                <span className="leading-relaxed text-[#c7d2e1]">{t(key)}</span>
              </li>
            ))}
          </ul>
        </div>
        <p className="text-xs text-muted-foreground">{t("login.footer")}</p>
      </div>

      {/* Sign-in */}
      <div className="flex items-center justify-center p-6">
        <div className="w-full max-w-sm space-y-7">
          <div className="space-y-2">
            <span className="flex h-9 w-9 items-center justify-center rounded-md bg-primary text-white lg:hidden">
              <AgentgramLogo className="h-5 w-5" />
            </span>
            <h1 className="text-2xl font-semibold tracking-tight">{t("login.title")}</h1>
            <p className="text-sm text-muted-foreground">{t("login.subtitle")}</p>
          </div>

          {loading ? (
            <div className="space-y-3" aria-busy="true">
              <div className="h-10 animate-pulse rounded-md bg-muted" />
              <div className="h-10 animate-pulse rounded-md bg-muted" />
            </div>
          ) : (
            <div className="space-y-4">
              {nonBasicProviders.map((provider) => (
                <a
                  key={provider.type}
                  href={provider.login_url}
                  className="flex w-full items-center justify-center gap-2 rounded-md bg-primary px-4 py-2.5 text-sm font-medium text-primary-foreground shadow-sm transition-colors hover:bg-primary/90"
                >
                  {provider.type === "oidc" ? t("login.sso") : t("login.with", { name: provider.name })}
                </a>
              ))}

              {basicProvider && (
                <>
                  {nonBasicProviders.length > 0 && (
                    <div className="relative">
                      <div className="absolute inset-0 flex items-center">
                        <div className="w-full border-t" />
                      </div>
                      <div className="relative flex justify-center text-xs">
                        <span className="bg-background px-2 text-muted-foreground">{t("login.or")}</span>
                      </div>
                    </div>
                  )}
                  <form onSubmit={handleBasicLogin} className="space-y-3">
                    <div className="space-y-1.5">
                      <label htmlFor="login-username" className="text-xs font-medium">{t("login.username")}</label>
                      <input id="login-username" type="text" value={basicUsername} onChange={(e) => setBasicUsername(e.target.value)} className={inputCls} required autoComplete="username" />
                    </div>
                    <div className="space-y-1.5">
                      <label htmlFor="login-password" className="text-xs font-medium">{t("login.password")}</label>
                      <input id="login-password" type="password" value={basicPassword} onChange={(e) => setBasicPassword(e.target.value)} className={inputCls} required autoComplete="current-password" />
                    </div>
                    {basicError && (
                      <p role="alert" className="rounded-md bg-destructive/10 px-3 py-2 text-sm text-destructive">{basicError}</p>
                    )}
                    <button
                      type="submit"
                      disabled={basicLoading}
                      className={`w-full rounded-md px-4 py-2.5 text-sm font-medium shadow-sm transition-colors disabled:opacity-50 ${
                        nonBasicProviders.length > 0 ? "border bg-card hover:bg-accent" : "bg-primary text-primary-foreground hover:bg-primary/90"
                      }`}
                    >
                      {basicLoading ? t("login.signingIn") : t("login.signIn")}
                    </button>
                  </form>
                </>
              )}

              {providers.length === 0 && (
                <p className="rounded-md border border-dashed px-4 py-6 text-center text-sm text-muted-foreground">
                  {t("login.noProviders")}
                </p>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
