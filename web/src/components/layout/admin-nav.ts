import {
  BarChart3,
  BookOpen,
  Bot,
  Brain,
  KeyRound,
  Layers,
  ScrollText,
  Server,
  Settings,
  ShieldCheck,
  Users,
  UsersRound,
  type LucideIcon,
} from "lucide-react";
import type { TranslationKey } from "@/lib/i18n";

export interface AdminNavItem {
  href: string;
  label: TranslationKey;
  icon: LucideIcon;
  /** Visible to editors; everything else is admin-only. */
  editor?: boolean;
}

export interface AdminNavSection {
  label: TranslationKey;
  items: AdminNavItem[];
}

// One definition for the admin sidebar, the command palette and the admin
// layout's editor gate.
export const ADMIN_SECTIONS: AdminNavSection[] = [
  {
    label: "nav.section.gateway",
    items: [
      { href: "/admin/agents", label: "nav.admin.agents", icon: Bot, editor: true },
      { href: "/admin/mcp", label: "nav.admin.mcp", icon: Server, editor: true },
      { href: "/admin/toolsets", label: "nav.admin.toolsets", icon: Layers, editor: true },
      { href: "/admin/skills", label: "nav.admin.skills", icon: BookOpen, editor: true },
      { href: "/admin/groups", label: "nav.admin.groups", icon: UsersRound },
    ],
  },
  {
    label: "nav.section.access",
    items: [
      { href: "/admin/policies", label: "nav.admin.policies", icon: ShieldCheck, editor: true },
      { href: "/admin/users", label: "nav.admin.users", icon: Users },
    ],
  },
  {
    label: "nav.section.models",
    items: [
      { href: "/admin/providers", label: "nav.admin.providers", icon: KeyRound },
      { href: "/admin/llm", label: "nav.admin.llm", icon: Brain },
    ],
  },
  {
    label: "nav.section.insights",
    items: [
      { href: "/admin/observability", label: "nav.admin.observability", icon: BarChart3 },
      { href: "/admin/audit", label: "nav.admin.audit", icon: ScrollText },
      { href: "/admin/settings", label: "nav.admin.settings", icon: Settings },
    ],
  },
];

export const ADMIN_ITEMS: AdminNavItem[] = ADMIN_SECTIONS.flatMap((s) => s.items);

export const EDITOR_PATHS: string[] = ADMIN_ITEMS.filter((i) => i.editor).map((i) => i.href);

export function findAdminItem(pathname: string): { section: AdminNavSection; item: AdminNavItem } | null {
  for (const section of ADMIN_SECTIONS) {
    for (const item of section.items) {
      if (pathname === item.href || pathname.startsWith(item.href + "/")) return { section, item };
    }
  }
  return null;
}
