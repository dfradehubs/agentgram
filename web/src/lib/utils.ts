import { clsx, type ClassValue } from "clsx"
import { twMerge } from "tailwind-merge"

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

/**
 * Two-letter monogram for avatars: the first letters of the first two words,
 * or the first two letters of a single-word name.
 */
export function monogram(name: string): string {
  const words = name.trim().split(/[\s\-_]+/).filter(Boolean);
  const raw = words.length > 1 ? words[0][0] + words[1][0] : name.trim().slice(0, 2);
  return raw.toUpperCase();
}
