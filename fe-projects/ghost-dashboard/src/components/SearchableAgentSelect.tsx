import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, Search } from "lucide-react";
import { SEARCHABLE_SELECT_SEARCH_MIN_OPTION_COUNT } from "./SearchableSelect";
import { SearchableSelectDropdown } from "./SearchableSelectDropdown";
import { gits } from "../theme/gitsUi";

export type SearchableAgentItem = {
  id: string;
  name?: string;
  status?: string;
};

function compareAgentItems(
  a: SearchableAgentItem,
  b: SearchableAgentItem,
): number {
  const an = (a.name ?? a.id).toLowerCase();
  const bn = (b.name ?? b.id).toLowerCase();
  if (an !== bn) return an.localeCompare(bn);
  return a.id.localeCompare(b.id);
}

function optionLine(item: SearchableAgentItem): string {
  if (item.name) {
    const base = `${item.name} (${item.id})`;
    return item.status ? `${base} — ${item.status}` : base;
  }
  return item.status ? `${item.id} — ${item.status}` : item.id;
}

function collapsedLabel(
  items: SearchableAgentItem[],
  value: string,
  emptyLabel: string,
): string {
  if (!value) return emptyLabel;
  const item = items.find((i) => i.id === value);
  if (!item) return value;
  return optionLine(item);
}

/** Substring match on id (required). Also matches name/status when present so labels remain discoverable. */
function itemMatchesQuery(item: SearchableAgentItem, q: string): boolean {
  const s = q.trim().toLowerCase();
  if (!s) return true;
  if (item.id.toLowerCase().includes(s)) return true;
  if (item.name?.toLowerCase().includes(s)) return true;
  if (item.status?.toLowerCase().includes(s)) return true;
  return false;
}

export type SearchableAgentSelectProps = {
  value: string;
  onChange: (agentId: string) => void;
  items: SearchableAgentItem[];
  allowEmpty?: boolean;
  /** Label for the “no agent” row and for the closed trigger when value is empty */
  emptyLabel?: string;
  disabled?: boolean;
  /** Classes on the outer wrapper (width, margin). */
  className?: string;
  /** Closed trigger; defaults to gits.input */
  triggerClassName?: string;
  id?: string;
  searchPlaceholder?: string;
};

export function SearchableAgentSelect({
  value,
  onChange,
  items,
  allowEmpty = false,
  emptyLabel = "All agents",
  disabled = false,
  className = "",
  triggerClassName,
  id,
  searchPlaceholder = "Filter by id…",
}: SearchableAgentSelectProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");

  const sortedItems = useMemo(
    () => [...items].sort(compareAgentItems),
    [items],
  );

  const optionCount = sortedItems.length + (allowEmpty ? 1 : 0);
  const showSearch = optionCount > SEARCHABLE_SELECT_SEARCH_MIN_OPTION_COUNT;

  const filtered = useMemo(() => {
    if (!showSearch || !query.trim()) return sortedItems;
    return sortedItems.filter((it) => itemMatchesQuery(it, query));
  }, [sortedItems, query, showSearch]);

  const qLower = query.trim().toLowerCase();
  const emptyVisible =
    allowEmpty &&
    (!showSearch || !qLower || emptyLabel.toLowerCase().includes(qLower));

  const triggerText = useMemo(
    () => collapsedLabel(sortedItems, value, emptyLabel),
    [sortedItems, value, emptyLabel],
  );

  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      const target = e.target as Node;
      if (rootRef.current?.contains(target)) return;
      if (panelRef.current?.contains(target)) return;
      setOpen(false);
      setQuery("");
    };
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, [open]);

  const pick = (next: string) => {
    onChange(next);
    setOpen(false);
    setQuery("");
  };

  const toggleOpen = () => {
    if (disabled) return;
    if (open) {
      setOpen(false);
      setQuery("");
      return;
    }
    setQuery("");
    setOpen(true);
    if (showSearch) {
      queueMicrotask(() => inputRef.current?.focus());
    }
  };

  const baseTrigger = triggerClassName ?? gits.input;

  const noMatches = showSearch && filtered.length === 0 && !emptyVisible;

  return (
    <div ref={rootRef} className={`relative ${className}`}>
      <button
        type="button"
        id={id}
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={toggleOpen}
        className={`${baseTrigger} flex w-full items-center justify-between gap-2 text-left disabled:opacity-50`}
      >
        <span className="min-w-0 truncate">{triggerText}</span>
        <ChevronDown
          className={`h-4 w-4 shrink-0 opacity-60 transition ${open ? "rotate-180" : ""}`}
        />
      </button>
      <SearchableSelectDropdown
        open={open}
        anchorRef={rootRef}
        panelRef={panelRef}
      >
        {showSearch ? (
          <div className="flex shrink-0 items-center gap-2 border-b border-slate-800/80 px-2 py-2">
            <Search className="h-4 w-4 shrink-0 text-slate-500" aria-hidden />
            <input
              ref={inputRef}
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  e.stopPropagation();
                  setOpen(false);
                  setQuery("");
                }
              }}
              placeholder={searchPlaceholder}
              className="min-w-0 flex-1 bg-transparent text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none"
            />
          </div>
        ) : null}
        <ul
          className="min-h-0 flex-1 overflow-y-auto py-1 text-sm"
          role="listbox"
        >
          {emptyVisible ? (
            <li key="__empty">
              <button
                type="button"
                role="option"
                aria-selected={value === ""}
                className={`w-full px-3 py-2 text-left hover:bg-cyan-950/40 ${
                  value === ""
                    ? "bg-cyan-950/25 text-cyan-200"
                    : "text-slate-300"
                }`}
                onClick={() => pick("")}
              >
                {emptyLabel}
              </button>
            </li>
          ) : null}
          {filtered.map((it) => (
            <li key={it.id}>
              <button
                type="button"
                role="option"
                aria-selected={value === it.id}
                className={`w-full px-3 py-2 text-left hover:bg-cyan-950/40 ${
                  value === it.id
                    ? "bg-cyan-950/25 text-cyan-200"
                    : "text-slate-300"
                }`}
                onClick={() => pick(it.id)}
              >
                {it.name || it.status ? (
                  <>
                    <div className="font-mono text-xs leading-tight text-slate-400">
                      {it.id}
                    </div>
                    {it.name ? (
                      <div className="mt-0.5 text-slate-200">{it.name}</div>
                    ) : null}
                    {it.status ? (
                      <div className="mt-0.5 text-xs text-slate-500">
                        {it.status}
                      </div>
                    ) : null}
                  </>
                ) : (
                  <div className="font-mono text-sm text-slate-200">
                    {it.id}
                  </div>
                )}
              </button>
            </li>
          ))}
          {noMatches ? (
            <li className="px-3 py-3 text-center text-xs text-slate-500">
              No matching agents
            </li>
          ) : null}
        </ul>
      </SearchableSelectDropdown>
    </div>
  );
}
