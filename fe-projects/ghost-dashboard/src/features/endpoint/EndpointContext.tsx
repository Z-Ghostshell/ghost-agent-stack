/**
 * Thin React hook over `endpointStore` for components. Non-component code (api/client,
 * wsUrl, config) reads directly from the store so we don't have to thread context.
 */

import { useSyncExternalStore } from "react";
import {
  getSnapshot,
  getSelectedEndpoint,
  isReady,
  setSelectedId,
  setAdminKey,
  clearCurrentAdminKey,
  subscribe,
  type EndpointState,
} from "./endpointStore";
import type { EndpointDef } from "./endpointConfig";

export interface UseEndpoint extends EndpointState {
  selected: EndpointDef | null;
  ready: boolean;
  selectEndpoint: (id: string | null) => void;
  saveAdminKey: (id: string, key: string) => void;
  clearAdminKey: () => void;
}

export function useEndpoint(): UseEndpoint {
  const state = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  return {
    ...state,
    selected: getSelectedEndpoint(),
    ready: isReady(),
    selectEndpoint: setSelectedId,
    saveAdminKey: setAdminKey,
    clearAdminKey: clearCurrentAdminKey,
  };
}
