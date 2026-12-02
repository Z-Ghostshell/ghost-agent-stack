import { createContext, useContext } from "react";
import type { Tenant, UserWithGrants } from "../api/types";

export type TenantContextValue = {
  tenants: Tenant[];
  tenantId: string | null;
  tenant: Tenant | null;
  loading: boolean;
  error: string | null;
  setTenantId: (id: string | null) => void;
  reloadTenants: () => Promise<void>;
  hasAdminKey: boolean;
  /** Users in the selected tenant (empty until a tenant is selected). */
  users: UserWithGrants[];
  usersLoading: boolean;
  usersError: string | null;
  /** Active vault user for writes / “act as” across tabs. */
  userId: string | null;
  user: UserWithGrants | null;
  setUserId: (id: string | null) => void;
  reloadUsers: () => Promise<void>;
};

export const TenantCtx = createContext<TenantContextValue | null>(null);

export function useTenant(): TenantContextValue {
  const ctx = useContext(TenantCtx);
  if (!ctx) throw new Error("useTenant must be used within TenantProvider");
  return ctx;
}
