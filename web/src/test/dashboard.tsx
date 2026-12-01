import { act } from "react-dom/test-utils";
import { Dashboard } from "../features/dashboard/dashboard";
import type { RepoInfo } from "../lib/types";
import { root, settle } from "./dom";

export const repo = (overrides: Partial<RepoInfo> = {}): RepoInfo => ({
  path: "/a",
  owner: "acme",
  repo: "a",
  initialized: true,
  has_remote: true,
  storage_configured: true,
  ...overrides,
});

export async function renderDashboard(info = repo()) {
  await act(async () => {
    root.render(
      <>
        <Dashboard repo={info} />
      </>,
    );
  });
  await settle();
}

export const snapshot = {
  workspace_id: "workspace-a",
  environments: [{ name: "default", current: true }],
  hidden_environments: 0,
  secrets: { environment: "default", secrets: [{ key: "KEY", value: "value" }] },
  conflicts: null,
};
