import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";

const PANEL_MAX_HEIGHT = 240;
const GAP = 4;

export type SearchableSelectDropdownProps = {
  open: boolean;
  anchorRef: RefObject<HTMLElement | null>;
  panelRef?: RefObject<HTMLDivElement | null>;
  minWidth?: string;
  children: ReactNode;
};

type PanelStyle = CSSProperties & {
  maxHeight: number;
};

function computePanelStyle(
  anchor: HTMLElement,
  panelHeight: number,
): PanelStyle {
  const rect = anchor.getBoundingClientRect();
  const minWidthPx = 12 * 16;
  const width = Math.max(rect.width, minWidthPx);
  const left = rect.left;

  const spaceBelow = window.innerHeight - rect.bottom - GAP;
  const spaceAbove = rect.top - GAP;
  const estimatedHeight = Math.min(PANEL_MAX_HEIGHT, Math.max(panelHeight, 1));
  const openDown = spaceBelow >= estimatedHeight || spaceBelow >= spaceAbove;

  if (openDown) {
    return {
      position: "fixed",
      top: rect.bottom + GAP,
      left,
      width,
      maxHeight: Math.min(PANEL_MAX_HEIGHT, Math.max(spaceBelow, 80)),
      zIndex: 200,
    };
  }

  return {
    position: "fixed",
    bottom: window.innerHeight - rect.top + GAP,
    left,
    width,
    maxHeight: Math.min(PANEL_MAX_HEIGHT, Math.max(spaceAbove, 80)),
    zIndex: 200,
  };
}

export function SearchableSelectDropdown({
  open,
  anchorRef,
  panelRef,
  minWidth = "12rem",
  children,
}: SearchableSelectDropdownProps) {
  const internalPanelRef = useRef<HTMLDivElement>(null);
  const resolvedPanelRef = panelRef ?? internalPanelRef;
  const [style, setStyle] = useState<PanelStyle | null>(null);

  const updatePosition = useCallback(() => {
    const anchor = anchorRef.current;
    if (!anchor) return;
    const panelHeight =
      resolvedPanelRef.current?.offsetHeight ?? PANEL_MAX_HEIGHT;
    setStyle(computePanelStyle(anchor, panelHeight));
  }, [anchorRef, resolvedPanelRef]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const raf = requestAnimationFrame(updatePosition);
    return () => cancelAnimationFrame(raf);
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const onScrollOrResize = () => updatePosition();
    window.addEventListener("resize", onScrollOrResize);
    window.addEventListener("scroll", onScrollOrResize, true);
    return () => {
      window.removeEventListener("resize", onScrollOrResize);
      window.removeEventListener("scroll", onScrollOrResize, true);
    };
  }, [open, updatePosition]);

  if (!open || typeof document === "undefined") return null;

  const panelStyle: CSSProperties = style
    ? { ...style, minWidth }
    : { position: "fixed", visibility: "hidden", zIndex: 200, minWidth };

  return createPortal(
    <div
      ref={resolvedPanelRef}
      className="flex flex-col overflow-hidden rounded-lg border border-cyan-500/30 bg-slate-950 shadow-lg shadow-black/40"
      style={panelStyle}
    >
      {children}
    </div>,
    document.body,
  );
}
