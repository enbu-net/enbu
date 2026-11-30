import { describe, expect, it, vi } from "vite-plus/test";
import { act } from "react-dom/test-utils";
import { backend } from "../../lib/backend";
import { createAppError } from "../../lib/app-error";
import { writeClipboard } from "../../lib/platform";
import { container, openDialog, queryButton, root, settle, setupDom } from "../../test/dom";
import { InviteDialog } from "./invite-dialog";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
vi.mock("../../lib/platform", () => ({ writeClipboard: vi.fn(async () => {}) }));

setupDom();

const mocked = vi.mocked(backend);

describe("InviteDialog", () => {
  it("shows the invite code and copies it", async () => {
    mocked.InviteCode.mockResolvedValueOnce("enbu1-xyz");
    act(() => root.render(<InviteDialog open onClose={() => {}} />));
    await settle();
    expect(openDialog()?.textContent).toContain("enbu1-xyz");
    await act(async () => queryButton("Copy: Invite code")?.click());
    expect(writeClipboard).toHaveBeenCalledWith("enbu1-xyz");
    expect(container.ownerDocument.body.textContent).toContain("Copied");
  });

  it("shows why there is no code", async () => {
    mocked.InviteCode.mockRejectedValueOnce(createAppError("not_initialized"));
    act(() => root.render(<InviteDialog open onClose={() => {}} />));
    await settle();
    expect(openDialog()?.textContent).toContain("Set up enbu for this repository first.");
  });

  it("asks for nothing while closed", () => {
    act(() => root.render(<InviteDialog open={false} onClose={() => {}} />));
    expect(mocked.InviteCode).not.toHaveBeenCalled();
    expect(openDialog()).toBeNull();
  });
});
