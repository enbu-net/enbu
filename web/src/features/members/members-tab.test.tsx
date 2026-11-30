import { describe, expect, it, vi } from "vite-plus/test";
import { act } from "react-dom/test-utils";
import { backend } from "../../lib/backend";
import type { MemberInfo } from "../../lib/types";
import { container, queryButton, root, settle, setupDom } from "../../test/dom";
import { MembersTab } from "./members-tab";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);

const member = (fingerprint: string): MemberInfo => ({
  device_id: "d".repeat(64),
  fingerprint,
  name: "",
  recipient: "age1pq1test",
  algorithm: "p256",
  manages_members: false,
  roles: [],
  self: false,
});

function renderTab(repoPath: string) {
  act(() => {
    root.render(
      <>
        <MembersTab
          repoPath={repoPath}
          recoveryTargets=""
          rememberRecovery={vi.fn()}
          clearRecovery={vi.fn()}
        />
      </>,
    );
  });
}

describe("MembersTab", () => {
  it("reloads members by repository path and ignores stale completions", async () => {
    let resolveA!: (value: MemberInfo[]) => void;
    let resolveB!: (value: MemberInfo[]) => void;
    mocked.ListMembers.mockImplementationOnce(
      () => new Promise((resolve) => (resolveA = resolve)),
    ).mockImplementationOnce(() => new Promise((resolve) => (resolveB = resolve)));

    renderTab("/a");
    renderTab("/b");
    expect(mocked.ListMembers).toHaveBeenCalledTimes(2);

    await act(async () => resolveB([member("new-key")]));
    await settle();
    expect(container.textContent).toContain("new-key");

    await act(async () => resolveA([member("old-key")]));
    await settle();
    expect(container.textContent).toContain("new-key");
    expect(container.textContent).not.toContain("old-key");
  });

  it("reloads the members on Refresh", async () => {
    mocked.ListMembers.mockResolvedValue([]);
    renderTab("/a");
    await settle();
    mocked.ListMembers.mockClear();
    mocked.ListJoinRequests.mockClear();

    await act(async () => queryButton("Refresh")?.click());
    await settle();

    expect(mocked.ListMembers).toHaveBeenCalledTimes(1);
    expect(mocked.ListJoinRequests).toHaveBeenCalledTimes(1);
  });
});
