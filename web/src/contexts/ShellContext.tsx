"use client";

import { createContext, useCallback, useContext, useMemo, useState } from "react";

interface ShellContextType {
  sidebarOpen: boolean;
  setSidebarOpen: (open: boolean) => void;
  toggleSidebar: () => void;
  paletteOpen: boolean;
  setPaletteOpen: (open: boolean) => void;
}

const ShellContext = createContext<ShellContextType | undefined>(undefined);

// ShellProvider owns the console chrome state shared by the chat and admin
// areas: whether the navigation sidebar is open and whether the ⌘K command
// palette is showing.
export function ShellProvider({ children }: { children: React.ReactNode }) {
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const toggleSidebar = useCallback(() => setSidebarOpen((v) => !v), []);

  const value = useMemo(
    () => ({ sidebarOpen, setSidebarOpen, toggleSidebar, paletteOpen, setPaletteOpen }),
    [sidebarOpen, toggleSidebar, paletteOpen],
  );
  return <ShellContext.Provider value={value}>{children}</ShellContext.Provider>;
}

export function useShell(): ShellContextType {
  const ctx = useContext(ShellContext);
  if (!ctx) {
    // Outside the provider (e.g. isolated component tests): inert defaults.
    return {
      sidebarOpen: true,
      setSidebarOpen: () => {},
      toggleSidebar: () => {},
      paletteOpen: false,
      setPaletteOpen: () => {},
    };
  }
  return ctx;
}
