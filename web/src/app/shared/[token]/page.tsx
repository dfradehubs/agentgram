"use client";

import { useEffect, useState } from "react";
import { useParams } from "next/navigation";
import { getSharedSession, cloneSharedSession } from "@/lib/api";
import { useT } from "@/lib/i18n";
import Link from "next/link";
import { Loader2, AlertCircle } from "lucide-react";

export default function SharedSessionPage() {
  const { token } = useParams<{ token: string }>();
  const t = useT();
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!token) return;

    let cancelled = false;

    (async () => {
      try {
        // Validate access first
        const info = await getSharedSession(token);
        if (cancelled) return;

        // Auto-clone immediately
        const { session } = await cloneSharedSession(token);
        if (cancelled) return;

        sessionStorage.setItem(
          "agentgram-pending-select",
          JSON.stringify({ agentId: info.agent_id, sessionId: session.session_id })
        );
        window.location.href = "/";
      } catch (err: unknown) {
        if (cancelled) return;
        const status = (err as { status?: number }).status;
        if (status === 403) {
          setError(t("shared.noAccess"));
        } else {
          setError(t("shared.expired"));
        }
      }
    })();

    return () => { cancelled = true; };
  }, [token, t]);

  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-6 bg-background px-4">
      <div className="flex items-center gap-2 text-sm font-semibold">
        <span className="flex h-7 w-7 items-center justify-center rounded-md bg-primary text-[13px] font-bold text-primary-foreground">A</span>
        Agentgram
      </div>
      <div className="w-full max-w-sm rounded-lg border bg-card p-6 text-center shadow-[0_1px_2px_rgb(15_23_42/0.04)]">
        {error ? (
          <>
            <span className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-lg bg-destructive/10 text-destructive">
              <AlertCircle className="h-5 w-5" />
            </span>
            <p className="text-sm font-medium text-foreground">{error}</p>
            <Link href="/" className="mt-4 inline-flex h-8 items-center rounded-md bg-primary px-3 text-[13px] font-medium text-primary-foreground hover:bg-primary/90">
              {t("nav.backToChat")}
            </Link>
          </>
        ) : (
          <>
            <Loader2 className="mx-auto mb-3 h-6 w-6 animate-spin text-primary" />
            <p className="text-sm text-muted-foreground">{t("shared.opening")}</p>
          </>
        )}
      </div>
    </div>
  );
}
