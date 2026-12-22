"use client";

import { ArrowLeft } from "lucide-react";
import { cn } from "@/lib/utils";

interface PageHeaderProps {
  title: React.ReactNode;
  description?: React.ReactNode;
  /** Right-aligned controls: filters, search and the primary action. */
  actions?: React.ReactNode;
  /** Renders a "back" link above the title (form views). */
  back?: { label: string; onClick: () => void };
  className?: string;
}

// PageHeader is the console's page heading pattern: optional back link,
// title, one-line description and the page's actions on the right.
export function PageHeader({ title, description, actions, back, className }: PageHeaderProps) {
  return (
    <div className={cn("mb-5 space-y-2", className)}>
      {back && (
        <button
          type="button"
          onClick={back.onClick}
          className="flex items-center gap-1 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          {back.label}
        </button>
      )}
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h1 className="page-title">{title}</h1>
          {description && <p className="max-w-3xl text-[13px] text-muted-foreground">{description}</p>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
    </div>
  );
}

interface EmptyPanelProps {
  icon: React.ElementType;
  title: string;
  description?: string;
  action?: React.ReactNode;
}

// EmptyPanel fills an empty list with what it is for and how to start.
export function EmptyPanel({ icon: Icon, title, description, action }: EmptyPanelProps) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 px-6 py-14 text-center">
      <span className="flex h-11 w-11 items-center justify-center rounded-lg bg-primary/10 text-primary">
        <Icon className="h-5 w-5" />
      </span>
      <div className="space-y-1">
        <p className="text-sm font-medium">{title}</p>
        {description && <p className="mx-auto max-w-sm text-[13px] text-muted-foreground">{description}</p>}
      </div>
      {action}
    </div>
  );
}

// Panel is the white card every console table and form section sits in.
export function Panel({ className, children }: { className?: string; children: React.ReactNode }) {
  return <div className={cn("overflow-hidden rounded-lg border bg-card shadow-[0_1px_2px_rgb(15_23_42/0.04)]", className)}>{children}</div>;
}

interface SearchInputProps {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
}

export function SearchInput({ value, onChange, placeholder }: SearchInputProps) {
  return (
    <div className="relative">
      <svg className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <circle cx="11" cy="11" r="7" />
        <path d="m21 21-4.3-4.3" />
      </svg>
      <input
        type="search"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        aria-label={placeholder}
        className="h-8 w-56 rounded-md border border-input bg-card pl-8 pr-2.5 text-[13px] outline-none placeholder:text-muted-foreground"
      />
    </div>
  );
}
