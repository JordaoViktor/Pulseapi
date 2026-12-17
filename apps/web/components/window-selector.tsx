"use client";

import { Button } from "@/components/ui/button";
import type { WindowKey } from "@/lib/types";

const WINDOWS: { key: WindowKey; label: string }[] = [
  { key: "1h", label: "1h" },
  { key: "24h", label: "24h" },
  { key: "7d", label: "7d" },
  { key: "30d", label: "30d" },
];

export function WindowSelector({ value, onChange }: { value: WindowKey; onChange: (w: WindowKey) => void }) {
  return (
    <div role="group" aria-label="Time window" className="inline-flex rounded-md border bg-background p-0.5">
      {WINDOWS.map((w) => (
        <Button
          key={w.key}
          type="button"
          size="sm"
          variant={value === w.key ? "default" : "ghost"}
          className="h-7 px-3"
          aria-pressed={value === w.key}
          onClick={() => onChange(w.key)}
        >
          {w.label}
        </Button>
      ))}
    </div>
  );
}
