/**
 * Thin React hook over `endpointStore` for components. Non-component code (api/client,
 * config) reads the store directly so we don't have to thread context.
 */

import { useSyncExternalStore } from "react";
import type { EndpointDef } from "./endpointConfig";
import {
  getSelectedEndpoint,
  getSnapshot,
  hasReadyEndpoint,
  setSelectedId,
  subscribe,
  type EndpointState,
} from "./endpointStore";

export interface UseEndpoint extends EndpointState {
  selected: EndpointDef | null;
  /** True when picker is satisfied (catalog empty OR an endpoint is selected). */
  ready: boolean;
  selectEndpoint: (id: string | null) => void;
}

export function useEndpoint(): UseEndpoint {
  const state = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  return {
    ...state,
    selected: getSelectedEndpoint(),
    ready: hasReadyEndpoint(),
    selectEndpoint: setSelectedId,
  };
}
