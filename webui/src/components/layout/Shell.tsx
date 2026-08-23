import { NavLink, Link } from "react-router-dom";
import {
  Activity,
  Gauge,
  Database,
  Coins,
  Github,
  ExternalLink,
} from "lucide-react";
import { cn } from "@/lib/format";
import type { ReactNode } from "react";

const nav = [
  { to: "/", label: "Dashboard", icon: Gauge },
  { to: "/requests", label: "Requests", icon: Activity },
  { to: "/models", label: "Models", icon: Database },
];

export function Shell({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-screen flex bg-neutral-50 dark:bg-neutral-950">
      <aside className="hidden md:flex w-60 shrink-0 flex-col border-r border-neutral-200 dark:border-neutral-800 bg-white/60 dark:bg-neutral-900/40 backdrop-blur">
        <div className="px-5 py-5 flex items-center gap-2">
          <div className="size-8 rounded-xl bg-gradient-to-br from-brand-500 to-brand-700 flex items-center justify-center shadow-lg shadow-brand-600/30">
            <Coins className="size-4 text-white" />
          </div>
          <div>
            <div className="text-sm font-semibold tracking-tight">WrongProxy</div>
            <div className="text-[11px] text-neutral-500 dark:text-neutral-400">
              AI API observability
            </div>
          </div>
        </div>
        <nav className="px-2 py-2 flex-1">
          {nav.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.to === "/"}
              className={({ isActive }) =>
                cn(
                  "flex items-center gap-2 px-3 py-2 my-0.5 rounded-lg text-sm transition-colors",
                  isActive
                    ? "bg-brand-500/10 text-brand-700 dark:text-brand-300"
                    : "text-neutral-600 dark:text-neutral-400 hover:bg-neutral-100 dark:hover:bg-neutral-800/50"
                )
              }
            >
              <item.icon className="size-4" />
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="px-4 py-4 border-t border-neutral-200 dark:border-neutral-800 text-[11px] text-neutral-500 space-y-1">
          <a
            href="https://models.dev"
            target="_blank"
            rel="noreferrer"
            className="flex items-center gap-1 hover:text-brand-600 dark:hover:text-brand-300"
          >
            models.dev <ExternalLink className="size-3" />
          </a>
          <a
            href="https://github.com/ersinkoc/wrongproxy"
            target="_blank"
            rel="noreferrer"
            className="flex items-center gap-1 hover:text-brand-600 dark:hover:text-brand-300"
          >
            <Github className="size-3" /> source
          </a>
        </div>
      </aside>

      <main className="flex-1 min-w-0">
        <header className="sticky top-0 z-10 h-14 flex items-center gap-4 px-6 border-b border-neutral-200 dark:border-neutral-800 bg-white/70 dark:bg-neutral-950/70 backdrop-blur">
          <Link to="/" className="md:hidden flex items-center gap-2">
            <Coins className="size-4 text-brand-500" />
            <span className="text-sm font-semibold">WrongProxy</span>
          </Link>
          <div className="ml-auto text-xs text-neutral-500 dark:text-neutral-400">
            <span className="kbd">/proxy/&lt;host&gt;/&lt;path&gt;</span> for transparent routing
          </div>
        </header>
        <div className="p-6 max-w-7xl mx-auto">{children}</div>
      </main>
    </div>
  );
}