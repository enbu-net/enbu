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

  it("tells when copying fails and lets the person try again", async () => {
    mocked.InviteCode.mockResolvedValueOnce("enbu1-xyz");
    vi.mocked(writeClipboard).mockRejectedValueOnce(new Error("denied"));
    act(() => root.render(<InviteDialog open onClose={() => {}} />));
    await settle();
    await act(async () => queryButton("Copy: Invite code")?.click());
    expect(openDialog()?.textContent).toContain("Could not copy.");
    await act(async () => queryButton("Copy: Invite code")?.click());
    expect(openDialog()?.textContent).not.toContain("Could not copy.");
    expect(openDialog()?.textContent).toContain("Copied");
  });

  it("asks again with nothing left from a failed opening", async () => {
    mocked.InviteCode.mockRejectedValueOnce(createAppError("unavailable")).mockResolvedValueOnce(
      "enbu1-again",
    );
    act(() => root.render(<InviteDialog open onClose={() => {}} />));
    await settle();
    expect(openDialog()?.textContent).toContain("The required service is unavailable.");
    act(() => root.render(<InviteDialog open={false} onClose={() => {}} />));
    act(() => root.render(<InviteDialog open onClose={() => {}} />));
    await settle();
    expect(openDialog()?.textContent).not.toContain("unavailable");
    expect(openDialog()?.textContent).toContain("enbu1-again");
  });

  it("asks for nothing while closed", () => {
    act(() => root.render(<InviteDialog open={false} onClose={() => {}} />));
    expect(mocked.InviteCode).not.toHaveBeenCalled();
    expect(openDialog()).toBeNull();
  });
});
