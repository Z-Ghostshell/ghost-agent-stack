import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronDown, Search } from "lucide-react";
import { SearchableSelectDropdown } from "./SearchableSelectDropdown";
import { gits } from "../theme/gitsUi";

/** Search field is shown only when option count is greater than this (including `allowEmpty` row). */
export const SEARCHABLE_SELECT_SEARCH_MIN_OPTION_COUNT = 8;

export type SearchableSelectItem = {
  value: string;
  title: string;
  detail?: string;
};

function itemMatchesQuery(item: SearchableSelectItem, q: string): boolean {
  const s = q.trim().toLowerCase();
  if (!s) return true;
  if (item.value.toLowerCase().includes(s)) return true;
  if (item.title.toLowerCase().includes(s)) return true;
  if (item.detail?.toLowerCase().includes(s)) return true;
  return false;
}

function collapsedLabel(
  value: string,
  items: SearchableSelectItem[],
  allowEmpty: boolean,
  emptyLabel: string,
): string {
  if (allowEmpty && value === "") return emptyLabel;
  const it = items.find((i) => i.value === value);
  if (it) return it.title;
  return value || emptyLabel;
}

export type SearchableSelectProps = {
  value: string;
  onChange: (next: string) => void;
  items: SearchableSelectItem[];
  allowEmpty?: boolean;
  emptyLabel?: string;
  disabled?: boolean;
  className?: string;
  triggerClassName?: string;
  id?: string;
  searchPlaceholder?: string;
  noMatchesText?: string;
  /** Native tooltip on the closed trigger */
  title?: string;
};

export function SearchableSelect({
  value,
  onChange,
  items,
  allowEmpty = false,
  emptyLabel = "—",
  disabled = false,
  className = "",
  triggerClassName,
  id,
  searchPlaceholder = "Search…",
  noMatchesText = "No matching options",
  title: triggerTitle,
}: SearchableSelectProps) {
  const rootRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");

  const optionCount = items.length + (allowEmpty ? 1 : 0);
  const showSearch = optionCount > SEARCHABLE_SELECT_SEARCH_MIN_OPTION_COUNT;

  const filteredItems = useMemo(() => {
    if (!showSearch || !query.trim()) return items;
    return items.filter((it) => itemMatchesQuery(it, query));
  }, [items, query, showSearch]);

  const qLower = query.trim().toLowerCase();
  const emptyVisible =
    allowEmpty &&
    (!showSearch || !qLower || emptyLabel.toLowerCase().includes(qLower));

  const triggerText = useMemo(
    () => collapsedLabel(value, items, allowEmpty, emptyLabel),
    [value, items, allowEmpty, emptyLabel],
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

  const noMatches = showSearch && filteredItems.length === 0 && !emptyVisible;

  return (
    <div ref={rootRef} className={`relative ${className}`}>
      <button
        type="button"
        id={id}
        title={triggerTitle}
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
          {filteredItems.map((it) => (
            <li key={it.value}>
              <button
                type="button"
                role="option"
                aria-selected={value === it.value}
                className={`w-full px-3 py-2 text-left hover:bg-cyan-950/40 ${
                  value === it.value
                    ? "bg-cyan-950/25 text-cyan-200"
                    : "text-slate-300"
                }`}
                onClick={() => pick(it.value)}
              >
                <div className="text-slate-200">{it.title}</div>
                {it.detail ? (
                  <div className="mt-0.5 text-xs text-slate-500">
                    {it.detail}
                  </div>
                ) : null}
              </button>
            </li>
          ))}
          {noMatches ? (
            <li className="px-3 py-3 text-center text-xs text-slate-500">
              {noMatchesText}
            </li>
          ) : null}
        </ul>
      </SearchableSelectDropdown>
    </div>
  );
}
