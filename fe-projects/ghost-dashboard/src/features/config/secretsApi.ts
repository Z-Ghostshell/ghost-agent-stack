import { apiFetch, apiGetJson, apiPostJson } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";

export type DevtoolsSecretRow = {
  id: string;
  scope: string;
  team_id?: string;
  agent_id?: string;
  secret_key: string;
  masked_value: string;
  undecryptable?: boolean;
  decrypt_error?: string;
  created_at: string;
  updated_at: string;
};

export async function listDevtoolsSecrets(): Promise<DevtoolsSecretRow[]> {
  const data = await apiGetJson<{ secrets: DevtoolsSecretRow[] }>(
    ghostPaths.devtoolsSecrets(),
  );
  return data.secrets ?? [];
}

export async function upsertDevtoolsSecret(body: {
  scope: string;
  team_id?: string;
  agent_id?: string;
  key: string;
  value: string;
}): Promise<{ id: string }> {
  return apiPostJson<{ status: string; id: string }>(
    ghostPaths.devtoolsSecrets(),
    body,
  );
}

export async function deleteDevtoolsSecret(id: string): Promise<void> {
  const res = await apiFetch(ghostPaths.devtoolsSecret(id), {
    method: "DELETE",
  });
  if (!res.ok) {
    const text = await res.text();
    throw new Error(
      `${res.status} ${res.statusText}${text ? `: ${text.slice(0, 200)}` : ""}`,
    );
  }
}
