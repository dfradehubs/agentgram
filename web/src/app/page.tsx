"use client";

import { useEffect } from "react";
import { Sidebar } from "@/components/layout/Sidebar";
import { ChatArea } from "@/components/layout/ChatArea";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import { useShell } from "@/contexts/ShellContext";
import { useT } from "@/lib/i18n";

export default function Home() {
  const { sidebarOpen, setSidebarOpen } = useShell();
  const t = useT();

  // Phones start with the drawer closed.
  useEffect(() => {
    if (window.matchMedia("(max-width: 767px)").matches) setSidebarOpen(false);
  }, [setSidebarOpen]);

  return (
    <div className="flex h-dvh w-full bg-background">
      <a href="#chat-main" className="skip-to-content">
        {t("a11y.skipToContent")}
      </a>
      <ErrorBoundary>
        <Sidebar isOpen={sidebarOpen} onClose={() => setSidebarOpen(false)} />
      </ErrorBoundary>
      <ErrorBoundary>
        <ChatArea />
      </ErrorBoundary>
    </div>
  );
}
