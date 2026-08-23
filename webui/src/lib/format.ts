import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function fmtNumber(n: number): string {
  if (n === null || n === undefined) return "0";
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${(n / 1000).toFixed(1)}K`;
  return `${(n / 1_000_000).toFixed(2)}M`;
}

export function fmtBytes(n: number): string {
  if (!n) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 ? 2 : 1)} ${units[i]}`;
}

export function fmtUSD(n: number): string {
  if (!n) return "$0.00";
  if (n < 0.01) return `$${n.toFixed(4)}`;
  return `$${n.toFixed(2)}`;
}

export function fmtTimeAgo(ts: number): string {
  const diff = (Date.now() / 1000) - ts;
  if (diff < 60) return `${Math.floor(diff)}s ago`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  return `${Math.floor(diff / 86400)}d ago`;
}

export function fmtDateTime(ts: number): string {
  const d = new Date(ts * 1000);
  return d.toLocaleString();
}

// Clamp a ratio into [0,1] and format it for display. Used by the cache-hit
// donut (CacheRatio) and the per-row pill (Requests) so they can never
// disagree on precision. 2 decimals below 10% (so 5.00% vs 5% never happens);
// integer otherwise.
export function formatRatio(ratio: number | null | undefined): string {
  if (ratio == null || !Number.isFinite(ratio)) return "0%";
  const clamped = Math.min(1, Math.max(0, ratio));
  if (clamped <= 0) return "0%";
  const pct = clamped * 100;
  return `${pct < 10 ? pct.toFixed(2) : pct.toFixed(0)}%`;
}