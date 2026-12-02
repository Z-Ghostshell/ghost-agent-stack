import { apiFetch, apiGetJson, apiPostJson } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";
import type { WorkspaceRepoEntry } from "./types";

export async function fetchWorkspaceRepos(
  agentId: string,
): Promise<WorkspaceRepoEntry[]> {
  const data = await apiGetJson<{ repos: WorkspaceRepoEntry[] }>(
    ghostPaths.agentWorkspaceRepos(agentId),
  );
  return Array.isArray(data.repos) ? data.repos : [];
}

export async function cloneWorkspaceRepo(
  agentId: string,
  body: { url: string; name?: string; branch?: string },
): Promise<{
  status: string;
  name?: string;
  branch?: string;
  output?: string;
}> {
  return apiPostJson(ghostPaths.agentWorkspaceRepos(agentId), body);
}

export async function workspaceRepoAction(
  agentId: string,
  name: string,
  action: "pull" | "push" | "status" | "remove",
): Promise<{ status: string; name: string; output?: string; stderr?: string }> {
  return apiPostJson(
    ghostPaths.agentWorkspaceRepoAction(agentId, name, action),
    {},
  );
}

export async function getAgentSecretsMasked(
  agentId: string,
): Promise<Record<string, string>> {
  const data = await apiGetJson<{ secrets?: Record<string, string> }>(
    ghostPaths.agentSecrets(agentId),
  );
  return data.secrets && typeof data.secrets === "object" ? data.secrets : {};
}

export async function postAgentSecrets(
  agentId: string,
  secrets: Record<string, string>,
): Promise<void> {
  await apiPostJson(ghostPaths.agentSecrets(agentId), { secrets });
}

export async function patchAgentEnv(
  agentId: string,
  env: Record<string, string>,
): Promise<void> {
  const res = await apiFetch(ghostPaths.agentEnv(agentId), {
    method: "PATCH",
    body: JSON.stringify({ env }),
  });
  if (!res.ok) {
    const text = await res.text();
    throw new Error(`${res.status}: ${text.slice(0, 200)}`);
  }
}

export async function agentHasGithubRepoTool(
  agentId: string,
): Promise<boolean> {
  try {
    const rows = await apiGetJson<{ name: string }[]>(
      ghostPaths.agentTools(agentId),
    );
    return (
      Array.isArray(rows) && rows.some((r) => r.name === "devtools.github-repo")
    );
  } catch {
    return false;
  }
}
