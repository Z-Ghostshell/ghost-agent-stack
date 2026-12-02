import { useCallback, useMemo, useState } from "react";

export interface ColumnDef {
  id: string;
  label: string;
}

function defaultsFor(ids: readonly string[]): Record<string, boolean> {
  return Object.fromEntries(ids.map((id) => [id, true]));
}

function ensureAtLeastOne(
  ids: readonly string[],
  vis: Record<string, boolean>,
): Record<string, boolean> {
  if (ids.some((id) => vis[id])) return vis;
  if (ids.length === 0) return vis;
  return { ...vis, [ids[0]]: true };
}

function loadFromStorage(
  storageKey: string,
  ids: readonly string[],
): Record<string, boolean> {
  const base = defaultsFor(ids);
  if (typeof window === "undefined") return base;
  try {
    const raw = localStorage.getItem(storageKey);
    if (!raw) return base;
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const next = { ...base };
    for (const id of ids) {
      if (Object.prototype.hasOwnProperty.call(parsed, id)) {
        next[id] = Boolean(parsed[id]);
      }
    }
    return ensureAtLeastOne(ids, next);
  } catch {
    return base;
  }
}

export function useColumnVisibility(
  storageKey: string,
  columns: readonly ColumnDef[],
) {
  const ids = useMemo(() => columns.map((c) => c.id), [columns]);

  const [visibility, setVisibility] = useState<Record<string, boolean>>(() =>
    loadFromStorage(storageKey, ids),
  );

  const persist = useCallback(
    (next: Record<string, boolean>) => {
      if (typeof window === "undefined") return;
      try {
        localStorage.setItem(storageKey, JSON.stringify(next));
      } catch {
        /* quota / private mode */
      }
    },
    [storageKey],
  );

  const setColumn = useCallback(
    (id: string, on: boolean) => {
      setVisibility((prev) => {
        const candidate = { ...prev, [id]: on };
        const next = ensureAtLeastOne(ids, candidate);
        persist(next);
        return next;
      });
    },
    [ids, persist],
  );

  const toggle = useCallback(
    (id: string) => {
      setVisibility((prev) => {
        const candidate = { ...prev, [id]: !prev[id] };
        const next = ensureAtLeastOne(ids, candidate);
        persist(next);
        return next;
      });
    },
    [ids, persist],
  );

  const isVisible = useCallback(
    (id: string) => visibility[id] !== false,
    [visibility],
  );

  const visibleCount = useMemo(
    () => ids.filter((id) => visibility[id] !== false).length,
    [ids, visibility],
  );

  return { visibility, isVisible, toggle, setColumn, visibleCount, columns };
}
