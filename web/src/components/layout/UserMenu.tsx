"use client";

import Link from "next/link";
import { useUser } from "@/hooks/useUser";
import { usePreferencesContext } from "@/contexts/PreferencesContext";
import { useT } from "@/lib/i18n";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ChevronsUpDown, Github, Globe, LogOut, Monitor, Moon, Shield, Sun, MessageSquare } from "lucide-react";

// UserMenu is the account block at the bottom of the navigation: identity,
// role, and the preferences that used to live in the top header.
export function UserMenu({ area }: { area: "chat" | "admin" }) {
  const { user, isAdmin, role, displayName, logout, disconnectGitHub } = useUser();
  const { preferences, updatePreference } = usePreferencesContext();
  const t = useT();
  const canAccessAdmin = isAdmin || role === "editor";
  const isAnonymous = !user || user.email === "anonymous@localhost";
  const initials = displayName
    .split(/[\s.@_-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]?.toUpperCase())
    .join("") || "?";
  const roleLabel = isAdmin ? t("role.admin") : role === "editor" ? t("role.editor") : t("role.viewer");

  const ThemeIcon = preferences.theme === "dark" ? Moon : preferences.theme === "light" ? Sun : Monitor;

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          className="flex w-full items-center gap-2.5 rounded-md px-2 py-2 text-left transition-colors hover:bg-accent"
          aria-label={t("settings.label")}
        >
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-slate-500/80 text-[11px] font-semibold text-white">
            {initials}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[13px] font-medium text-white">{displayName}</span>
            <span className="block truncate text-[11px] text-muted-foreground">
              {isAnonymous ? roleLabel : `${roleLabel} · ${user?.email}`}
            </span>
          </span>
          <ChevronsUpDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side="top" align="start" className="w-60">
        <DropdownMenuLabel className="flex items-center gap-2">
          <ThemeIcon className="h-3.5 w-3.5" />
          {t("settings.theme")}
        </DropdownMenuLabel>
        <DropdownMenuRadioGroup
          value={preferences.theme}
          onValueChange={(v) => updatePreference("theme", v as "light" | "dark" | "system")}
        >
          <DropdownMenuRadioItem value="system">{t("settings.themeSystem")}</DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="light">{t("settings.themeLight")}</DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="dark">{t("settings.themeDark")}</DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>

        {area === "chat" && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuLabel>{t("settings.chatWidth")}</DropdownMenuLabel>
            <DropdownMenuRadioGroup
              value={preferences.chatWidth}
              onValueChange={(v) => updatePreference("chatWidth", v as "normal" | "wide" | "full")}
            >
              <DropdownMenuRadioItem value="normal">{t("settings.chatWidthNormal")}</DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="wide">{t("settings.chatWidthWide")}</DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="full">{t("settings.chatWidthFull")}</DropdownMenuRadioItem>
            </DropdownMenuRadioGroup>
          </>
        )}

        <DropdownMenuSeparator />
        <DropdownMenuLabel className="flex items-center gap-2">
          <Globe className="h-3.5 w-3.5" />
          {t("settings.language")}
        </DropdownMenuLabel>
        <DropdownMenuRadioGroup
          value={preferences.locale}
          onValueChange={(v) => updatePreference("locale", v as "es" | "en")}
        >
          <DropdownMenuRadioItem value="en">English</DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="es">Espa&#241;ol</DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>

        <DropdownMenuSeparator />
        <DropdownMenuLabel className="flex items-center gap-2">
          <Github className="h-3.5 w-3.5" />
          GitHub
        </DropdownMenuLabel>
        {user?.githubConnected ? (
          <DropdownMenuItem onClick={disconnectGitHub}>
            {t("settings.disconnectGithub", { name: user.githubUsername || "GitHub" })}
          </DropdownMenuItem>
        ) : (
          <DropdownMenuItem onClick={() => (window.location.href = "/auth/github/login")}>
            {t("settings.connectGithub")}
          </DropdownMenuItem>
        )}

        {(canAccessAdmin || area === "admin") && <DropdownMenuSeparator />}
        {area === "admin" ? (
          <DropdownMenuItem asChild>
            <Link href="/" className="flex items-center gap-2">
              <MessageSquare className="h-3.5 w-3.5" />
              {t("nav.backToChat")}
            </Link>
          </DropdownMenuItem>
        ) : (
          canAccessAdmin && (
            <DropdownMenuItem asChild>
              <Link href="/admin" className="flex items-center gap-2">
                <Shield className="h-3.5 w-3.5" />
                {t("nav.adminConsole")}
              </Link>
            </DropdownMenuItem>
          )
        )}
        {!isAnonymous && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={logout} className="flex items-center gap-2">
              <LogOut className="h-3.5 w-3.5" />
              {t("settings.logout")}
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
