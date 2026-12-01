import { describe, expect, it } from "vite-plus/test";
import { resolveWorkspaceEnvironment, workspaceFromSnapshot } from "./use-workspace";

describe("resolveWorkspaceEnvironment", () => {
  it("keeps the requested environment when it exists", () => {
    expect(
      resolveWorkspaceEnvironment("production", [
        { name: "staging", current: true },
        { name: "production", current: false },
      ]),
    ).toBe("production");
  });

  it("falls back to the new repository's current environment", () => {
    expect(
      resolveWorkspaceEnvironment("dev", [
        { name: "staging", current: true },
        { name: "production", current: false },
      ]),
    ).toBe("staging");
  });

  it("falls back to the first environment, or none", () => {
    expect(resolveWorkspaceEnvironment("", [{ name: "a", current: false }])).toBe("a");
    expect(resolveWorkspaceEnvironment("dev", [])).toBe("");
  });
});

describe("workspaceFromSnapshot", () => {
  it("sorts the environments by name and takes the shown one from the secrets", () => {
    const data = workspaceFromSnapshot({
      workspace_id: "w",
      environments: [
        { name: "prod", current: false },
        { name: "dev", current: true },
      ],
      hidden_environments: 1,
      secrets: { environment: "dev", secrets: [] },
      conflicts: null,
    } as unknown as Parameters<typeof workspaceFromSnapshot>[0]);
    expect(data.environments.map((env) => env.name)).toEqual(["dev", "prod"]);
    expect(data).toMatchObject({
      workspaceID: "w",
      currentEnvironment: "dev",
      hiddenEnvironments: 1,
    });
  });
});
