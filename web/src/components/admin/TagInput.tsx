"use client";

import { useState, useRef } from "react";
import { X } from "lucide-react";

interface TagInputProps {
  label?: string;
  values: string[];
  onChange: (values: string[]) => void;
  placeholder?: string;
}

export function TagInput({ label, values, onChange, placeholder }: TagInputProps) {
  const [input, setInput] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);

  const addTag = () => {
    const trimmed = input.trim();
    if (trimmed && !values.includes(trimmed)) {
      onChange([...values, trimmed]);
    }
    setInput("");
  };

  const removeTag = (index: number) => {
    onChange(values.filter((_, i) => i !== index));
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter") {
      e.preventDefault();
      addTag();
    }
    if (e.key === "Backspace" && input === "" && values.length > 0) {
      removeTag(values.length - 1);
    }
  };

  return (
    <div>
      {label && <label className="mb-1 block text-[13px] font-medium">{label}</label>}
      <div
        className="flex min-h-[34px] flex-wrap items-center gap-1 rounded-md border border-input bg-card px-1.5 py-1 text-sm focus-within:border-ring focus-within:ring-[3px] focus-within:ring-ring/15"
        onClick={() => inputRef.current?.focus()}
      >
        {values.map((value, i) => (
          <span
            key={i}
            className="flex items-center gap-1 rounded bg-primary/10 px-1.5 py-0.5 font-mono text-[11.5px] text-primary"
          >
            {value}
            <button
              type="button"
              onClick={(e) => { e.stopPropagation(); removeTag(i); }}
              aria-label={`Remove ${value}`}
              className="opacity-60 hover:opacity-100"
            >
              <X className="h-3 w-3" />
            </button>
          </span>
        ))}
        <input
          ref={inputRef}
          className="min-w-[120px] flex-1 bg-transparent px-1 py-0.5 text-sm outline-none placeholder:text-muted-foreground"
          value={input}
          onChange={e => setInput(e.target.value)}
          onKeyDown={handleKeyDown}
          onBlur={() => { if (input.trim()) addTag(); }}
          placeholder={values.length === 0 ? placeholder : ""}
          aria-label={label || placeholder}
        />
      </div>
    </div>
  );
}
