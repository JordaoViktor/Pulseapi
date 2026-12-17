"use client";

import * as React from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import { Activity, Bell, Globe2, LayoutDashboard, LogOut, Moon, Siren, Sun, Wifi, WifiOff } from "lucide-react";
import { api } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { useTheme } from "@/components/theme-provider";
import { RealtimeProvider, useRealtimeState } from "@/components/realtime-provider";
import { useSession } from "@/hooks/use-api";
import { LoadingState, ErrorState } from "@/components/states";

const nav = [
  { href: "/", label: "Overview", icon: LayoutDashboard, exact: true },
  { href: "/monitors", label: "Monitors", icon: Activity },
  { href: "/incidents", label: "Incidents", icon: Siren },
  { href: "/alerts", label: "Alerts", icon: Bell },
  { href: "/settings/status-page", label: "Status page", icon: Globe2 },
];

function ThemeToggle() {
  const { theme, toggleTheme } = useTheme();
  return (
    <Button variant="ghost" size="icon" onClick={toggleTheme} aria-label={theme === "dark" ? "Switch to light mode" : "Switch to dark mode"}>
      {theme === "dark" ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
    </Button>
  );
}

function ConnectionIndicator() {
  const { connected } = useRealtimeState();
  return (
    <span
      className="hidden items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs text-muted-foreground sm:inline-flex"
      title={connected ? "Realtime WebSocket connected" : "Realtime disconnected; polling every 10s"}
    >
      {connected ? <Wifi className="h-3 w-3 text-success" aria-hidden="true" /> : <WifiOff className="h-3 w-3" aria-hidden="true" />}
      {connected ? "Live" : "Polling"}
    </span>
  );
}

function ShellInner({ email, children }: { email: string; children: React.ReactNode }) {
  const pathname = usePathname();
  const router = useRouter();
  const qc = useQueryClient();
  const [signingOut, setSigningOut] = React.useState(false);

  const isActive = (href: string, exact?: boolean) => (exact ? pathname === href : pathname === href || pathname.startsWith(href + "/"));

  const logout = async () => {
    setSigningOut(true);
    try {
      await api.logout();
    } finally {
      qc.clear();
      router.replace("/login");
    }
  };

  return (
    <div className="min-h-screen bg-background md:grid md:grid-cols-[220px_1fr]">
      <aside className="hidden border-r bg-card md:flex md:min-h-screen md:flex-col">
        <div className="flex h-14 items-center gap-2 border-b px-4">
          <Activity className="h-5 w-5 text-primary" aria-hidden="true" />
          <Link href="/" className="text-base font-semibold tracking-tight">
            PulseAPI
          </Link>
        </div>
        <nav className="flex-1 space-y-1 p-3" aria-label="Main navigation">
          {nav.map((item) => {
            const Icon = item.icon;
            const active = isActive(item.href, item.exact);
            return (
              <Link
                key={item.href}
                href={item.href}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "flex items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors",
                  active ? "bg-primary/10 text-primary" : "text-muted-foreground hover:bg-accent hover:text-foreground",
                )}
              >
                <Icon className="h-4 w-4" aria-hidden="true" />
                {item.label}
              </Link>
            );
          })}
        </nav>
        <div className="border-t p-3">
          <p className="truncate px-1 pb-2 text-xs text-muted-foreground" title={email}>
            {email}
          </p>
          <Button variant="outline" size="sm" className="w-full" onClick={logout} disabled={signingOut}>
            <LogOut className="h-3.5 w-3.5" aria-hidden="true" />
            Sign out
          </Button>
        </div>
      </aside>

      <div className="flex min-h-screen flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between gap-2 border-b bg-background/90 px-4 backdrop-blur md:px-6">
          <div className="flex items-center gap-2 md:hidden">
            <Activity className="h-5 w-5 text-primary" aria-hidden="true" />
            <span className="font-semibold">PulseAPI</span>
          </div>
          <div className="hidden text-sm text-muted-foreground md:block">Self-hosted API monitoring</div>
          <div className="flex items-center gap-2">
            <ConnectionIndicator />
            <ThemeToggle />
            <Button variant="ghost" size="icon" className="md:hidden" onClick={logout} aria-label="Sign out" disabled={signingOut}>
              <LogOut className="h-4 w-4" />
            </Button>
          </div>
        </header>
        <nav className="flex gap-1 overflow-x-auto border-b bg-card px-2 py-1.5 md:hidden" aria-label="Mobile navigation">
          {nav.map((item) => {
            const Icon = item.icon;
            const active = isActive(item.href, item.exact);
            return (
              <Link
                key={item.href}
                href={item.href}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "flex shrink-0 items-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs font-medium",
                  active ? "bg-primary/10 text-primary" : "text-muted-foreground",
                )}
              >
                <Icon className="h-3.5 w-3.5" aria-hidden="true" />
                {item.label}
              </Link>
            );
          })}
        </nav>
        <main className="flex-1 p-4 md:p-6">{children}</main>
      </div>
    </div>
  );
}

export function AppShell({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const session = useSession();

  React.useEffect(() => {
    if (session.isError) {
      const status = (session.error as { status?: number } | null)?.status;
      if (status === 401 || status === 0) {
        if (status === 401) router.replace("/login");
      }
    }
  }, [session.isError, session.error, router]);

  if (session.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center">
        <LoadingState label="Checking session…" />
      </div>
    );
  }
  if (session.isError || !session.data) {
    return (
      <div className="mx-auto flex min-h-screen max-w-md items-center justify-center p-6">
        <div className="w-full space-y-3">
          <ErrorState error={session.error} onRetry={() => void session.refetch()} />
          <Button asChild variant="outline" className="w-full">
            <Link href="/login">Go to sign in</Link>
          </Button>
        </div>
      </div>
    );
  }
  return (
    <RealtimeProvider enabled>
      <ShellInner email={session.data.user.email}>{children}</ShellInner>
    </RealtimeProvider>
  );
}
