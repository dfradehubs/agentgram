"use client";

import Link from "next/link";
import { useUser } from "@/hooks/useUser";
import { usePathname, useRouter } from "next/navigation";
import { useEffect } from "react";
import { ChevronRight } from "lucide-react";
import { Skeleton } from "@/components/ui/skeleton";
import { AppSidebar } from "@/components/layout/AppSidebar";
import { SidebarToggle } from "@/components/layout/SidebarToggle";
import { EDITOR_PATHS, findAdminItem } from "@/components/layout/admin-nav";
import { useShell } from "@/contexts/ShellContext";
import { useT } from "@/lib/i18n";

export default function AdminLayout({ children }: { children: React.ReactNode }) {
  const { user, isAdmin, role, isLoading } = useUser();
  const router = useRouter();
  const pathname = usePathname();
  const { sidebarOpen, setSidebarOpen } = useShell();
  const t = useT();
  const canAccessAdmin = isAdmin || role === "editor";
  // Admins reach everything; editors only the editor sections.
  const sectionAllowed = isAdmin || EDITOR_PATHS.some((p) => pathname === p || pathname.startsWith(p + "/"));

  useEffect(() => {
    if (isLoading || !user) return;
    if (!canAccessAdmin) {
      router.replace("/");
    } else if (!sectionAllowed) {
      router.replace("/admin/agents");
    }
  }, [user, canAccessAdmin, sectionAllowed, isLoading, router]);

  useEffect(() => {
    if (window.matchMedia("(max-width: 767px)").matches) setSidebarOpen(false);
  }, [setSidebarOpen]);

  if (isLoading || !canAccessAdmin || !sectionAllowed) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <div className="space-y-3" aria-busy="true">
          <Skeleton className="h-4 w-48" />
          <Skeleton className="h-4 w-32" />
          <Skeleton className="h-4 w-40" />
        </div>
      </div>
    );
  }

  const current = findAdminItem(pathname);

  return (
    <div className="flex h-dvh bg-background">
      {sidebarOpen && (
        <>
          <div
            className="fixed inset-0 z-40 bg-black/40 md:hidden"
            onClick={() => setSidebarOpen(false)}
            aria-hidden="true"
          />
          <aside className="fixed inset-y-0 left-0 z-50 flex w-64 shrink-0 md:static md:z-auto md:w-[248px]">
            <AppSidebar area="admin" />
          </aside>
        </>
      )}
      <main className="admin-content flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b bg-card px-5">
          <SidebarToggle />
          <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-1.5 text-[13px]">
            <Link href="/admin" className="text-muted-foreground hover:text-foreground">
              {t("nav.adminConsole")}
            </Link>
            {current && (
              <>
                <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/60" />
                <span className="text-muted-foreground">{t(current.section.label)}</span>
                <ChevronRight className="h-3.5 w-3.5 text-muted-foreground/60" />
                <span className="truncate font-medium">{t(current.item.label)}</span>
              </>
            )}
          </nav>
          <span className="ml-auto hidden text-xs text-muted-foreground sm:inline">
            {user?.email && user.email !== "anonymous@localhost" ? user.email : null}
          </span>
        </header>
        <div className="min-h-0 flex-1 overflow-auto">
          <div className="mx-auto w-full max-w-[1400px] px-6 py-6">{children}</div>
        </div>
      </main>
    </div>
  );
}
