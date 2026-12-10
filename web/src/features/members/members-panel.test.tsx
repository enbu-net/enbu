import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { createAppError, displayError } from "../../lib/app-error";
import {
  container,
  openDialog,
  queryButton,
  root,
  settle,
  setupDom,
  typeInto,
} from "../../test/dom";
import { MembersPanel } from "./members-panel";
import { MemberAvatar, MemberRow, PendingRow } from "./member-rows";
import { defined } from "../../test/must";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);

const sampleMember = {
  device_id: "d".repeat(64),
  fingerprint: "abcd-ef01-2345-6789-abcd-ef01-2345-6789",
  name: "",
  recipient: "age1pq1test",
  algorithm: "p256",
  manages_members: false,
  roles: [],
  self: false,
};

describe("MemberAvatar", () => {
  it("uses the GitHub avatar and keeps initials as a fallback", () => {
    act(() => {
      root.render(<MemberAvatar username="octo cat" />);
    });
    const image = container.querySelector("img");
    expect(image?.src).toContain("avatars.githubusercontent.com/octo%20cat?size=76");
    expect(container.textContent).toContain("OC");
    act(() => {
      image?.dispatchEvent(new Event("error"));
    });
    expect(image?.style.display).toBe("none");
  });
});

describe("MemberRow", () => {
  it("shows a device fingerprint without assuming a GitHub account", () => {
    act(() => {
      root.render(<MemberRow member={sampleMember} />);
    });
    expect(container.textContent).toContain("abcd-ef01-2345-6789-abcd-ef01-2345-6789");
    expect(container.textContent).toContain("Member");
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("button")).toBeNull();
  });

  it("offers removal for others but never for this device", () => {
    const onRemove = vi.fn();
    act(() => {
      root.render(
        <>
          <MemberRow member={sampleMember} onRemove={onRemove} />
          <MemberRow
            member={{
              ...sampleMember,
              fingerprint: "self-self",
              self: true,
              manages_members: true,
            }}
            onRemove={onRemove}
          />
        </>,
      );
    });
    const buttons = container.querySelectorAll("button");
    expect(buttons).toHaveLength(1);
    act(() => buttons[0]?.click());
    expect(onRemove).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("Admin");
    expect(container.textContent).toContain("You");
  });
});

describe("accessibility: live regions", () => {
  it("loading state has role=status", async () => {
    act(() => {
      root.render(
        <MembersPanel
          members={[]}
          requests={[]}
          loading={true}
          error={null}
          onRefresh={() => {}}
          onApprove={async () => {}}
          onRemove={async () => {}}
          onRolesChanged={async () => {}}
          onErrorDismiss={() => {}}
        />,
      );
    });
    const status = container.querySelector('[role="status"]');
    expect(status).toBeTruthy();
  });
});

describe("MembersPanel actions", () => {
  it("delegates refreshing and error dismissal", async () => {
    const onRefresh = vi.fn();
    const onErrorDismiss = vi.fn();
    act(() => {
      root.render(
        <MembersPanel
          members={[]}
          requests={[]}
          loading={false}
          error={displayError("internal")}
          onRefresh={onRefresh}
          onApprove={async () => {}}
          onRemove={async () => {}}
          onRolesChanged={async () => {}}
          onErrorDismiss={onErrorDismiss}
        />,
      );
    });
    act(() => queryButton("Refresh")?.click());
    expect(onRefresh).toHaveBeenCalledTimes(1);
    act(() => container.querySelector<HTMLButtonElement>('button[aria-label="Close"]')?.click());
    expect(onErrorDismiss).toHaveBeenCalledTimes(1);
  });
});

describe("MembersPanel approval", () => {
  const request = {
    device_id: "e".repeat(64),
    fingerprint: "1111-2222-3333-4444-5555-6666-7777-8888",
    name: "",
    recipient: "age1pq1test",
    algorithm: "ed25519",
    requested_at: "2026-10-06T09:30:00Z",
  };

  function renderPanel(props: Partial<Parameters<typeof MembersPanel>[0]> = {}) {
    act(() => {
      root.render(
        <MembersPanel
          members={[{ ...sampleMember, self: true, manages_members: true }, sampleMember]}
          requests={[request]}
          loading={false}
          error={null}
          onRefresh={() => {}}
          onApprove={async () => {}}
          onRemove={async () => {}}
          onRolesChanged={async () => {}}
          onErrorDismiss={() => {}}
          {...props}
        />,
      );
    });
  }

  it("lists devices that are waiting for approval", () => {
    renderPanel();
    expect(container.textContent).toContain("Waiting for approval");
    expect(container.textContent).toContain(request.fingerprint);
    expect(queryButton("Approve")).toBeTruthy();
  });

  it("lets an admin reject a request and delete old ones", async () => {
    const onReject = vi.fn(async () => {});
    const onDeleteOldRequests = vi.fn(async () => 3);
    renderPanel({ onReject, onDeleteOldRequests });
    await act(async () => queryButton("Reject")?.click());
    expect(onReject).toHaveBeenCalledWith(request.device_id);
    await act(async () => queryButton("Delete old requests")?.click());
    await settle();
    expect(onDeleteOldRequests).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("Deleted 3 join requests.");
  });

  it("offers neither to a device that does not manage members", () => {
    renderPanel({
      members: [{ ...sampleMember, self: true }],
      onReject: async () => {},
      onDeleteOldRequests: async () => 0,
    });
    expect(queryButton("Reject")).toBeFalsy();
    expect(queryButton("Delete old requests")).toBeFalsy();
  });

  it("shows nothing about approval when no device is waiting", () => {
    renderPanel({ requests: [] });
    expect(container.textContent).not.toContain("Waiting for approval");
  });

  it("makes the admin compare the fingerprint before approving", async () => {
    const onApprove = vi.fn(async () => {});
    renderPanel({ onApprove });
    act(() => queryButton("Approve")?.click());

    const dialog = openDialog();
    expect(dialog?.querySelector('[data-testid="fingerprint"]')?.textContent).toBe(
      request.fingerprint,
    );
    const confirm = Array.from(dialog?.querySelectorAll("button") ?? []).find(
      (b) => b.textContent.trim() === "Approve",
    );
    expect(confirm?.hasAttribute("disabled")).toBe(true);
    act(() => confirm?.click());
    expect(onApprove).not.toHaveBeenCalled();

    const paste = pasteInput(dialog);
    // Another device's fingerprint never enables approval.
    await act(async () => typeInto(paste, "9999-2222-3333-4444-5555-6666-7777-8888"));
    expect(dialog?.textContent).toContain("Do not approve it.");
    expect(confirm?.hasAttribute("disabled")).toBe(true);
    // What a chat app made of the right one does.
    await act(async () =>
      typeInto(paste, " 1111 2222 3333 4444 5555 6666 7777 8888\n".toUpperCase()),
    );
    expect(dialog?.textContent).toContain("The fingerprint matches.");
    expect(confirm?.hasAttribute("disabled")).toBe(false);
    await act(async () => {
      confirm?.click();
      await Promise.resolve();
    });
    expect(onApprove).toHaveBeenCalledWith(request.device_id, "");
    expect(openDialog()).toBeNull();
  });

  it("runs a member change again when its re-encryption stopped part way", async () => {
    const onApprove = vi
      .fn(async () => {})
      .mockRejectedValueOnce(createAppError("reencrypt_incomplete"));
    renderPanel({ onApprove });
    act(() => queryButton("Approve")?.click());
    const dialog = openDialog();
    await act(async () => typeInto(pasteInput(dialog), request.fingerprint));
    const confirm = Array.from(dialog?.querySelectorAll("button") ?? []).find(
      (b) => b.textContent.trim() === "Approve",
    );
    await act(async () => {
      confirm?.click();
      await Promise.resolve();
    });
    await settle();
    expect(container.textContent).toContain("not re-encrypted yet");

    await act(async () => queryButton("Try again")?.click());
    await settle();
    expect(onApprove).toHaveBeenCalledTimes(2);
    expect(onApprove).toHaveBeenLastCalledWith(request.device_id, "");
    expect(container.textContent).not.toContain("not re-encrypted yet");
    expect(queryButton("Try again")).toBeFalsy();
  });

  it("offers no retry for other failures", async () => {
    const onApprove = vi.fn(async () => {}).mockRejectedValueOnce(createAppError("unavailable"));
    renderPanel({ onApprove });
    act(() => queryButton("Approve")?.click());
    const dialog = openDialog();
    await act(async () => typeInto(pasteInput(dialog), request.fingerprint));
    const confirm = Array.from(dialog?.querySelectorAll("button") ?? []).find(
      (b) => b.textContent.trim() === "Approve",
    );
    await act(async () => {
      confirm?.click();
      await Promise.resolve();
    });
    await settle();
    expect(queryButton("Try again")).toBeFalsy();
  });

  it("lets the admin name the member and warns about a name already in use", async () => {
    const onApprove = vi.fn(async () => {});
    renderPanel({
      onApprove,
      members: [{ ...sampleMember, self: true, manages_members: true, name: "Kota" }],
      requests: [{ ...request, name: "kota" }],
    });
    act(() => queryButton("Approve")?.click());
    const dialog = openDialog();
    const input = dialog?.querySelector<HTMLInputElement>("input:not([type])");
    if (!input) throw new Error("no name field");
    expect(input).not.toBe(pasteInput(dialog));
    expect(input.value).toBe("kota");
    expect(dialog?.textContent).toContain("already has this name");
    // An empty field keeps the requested name, so the warning stays.
    await act(async () => typeInto(input, "  "));
    expect(dialog?.textContent).toContain("already has this name");
    await act(async () => typeInto(input, " Sato "));
    expect(dialog?.textContent).not.toContain("already has this name");
    await act(async () => typeInto(pasteInput(dialog), request.fingerprint));
    const confirm = Array.from(dialog?.querySelectorAll("button") ?? []).find(
      (b) => b.textContent.trim() === "Approve",
    );
    await act(async () => {
      confirm?.click();
      await Promise.resolve();
    });
    expect(onApprove).toHaveBeenCalledWith(request.device_id, "Sato");
  });

  it("offers an admin to invite, and nobody else", () => {
    renderPanel();
    expect(queryButton("Invite")).toBeTruthy();
    renderPanel({ members: [{ ...sampleMember, self: true, manages_members: false }] });
    expect(queryButton("Invite")).toBeNull();
  });

  it("can be cancelled without approving", () => {
    const onApprove = vi.fn(async () => {});
    renderPanel({ onApprove });
    act(() => queryButton("Approve")?.click());
    act(() => queryButton("Cancel")?.click());
    expect(openDialog()).toBeNull();
    expect(onApprove).not.toHaveBeenCalled();
  });

  it("removes a member only after confirmation", async () => {
    const onRemove = vi.fn(async () => {});
    renderPanel({ onRemove, requests: [] });
    const trigger = container.querySelector<HTMLButtonElement>(
      `button[aria-label^="Remove: ${sampleMember.fingerprint}"]`,
    );
    act(() => trigger?.click());
    expect(openDialog()?.textContent).toContain(sampleMember.fingerprint);
    expect(onRemove).not.toHaveBeenCalled();
    await act(async () => {
      container
        .querySelector<HTMLButtonElement>('dialog[open] button[aria-label^="Remove:"]')
        ?.click();
      await Promise.resolve();
    });
    expect(onRemove).toHaveBeenCalledWith(sampleMember.device_id);
  });

  it("reports a failed approval as a displayable error", async () => {
    renderPanel({
      onApprove: async () => {
        throw new Error("boom");
      },
    });
    act(() => queryButton("Approve")?.click());
    const dialog = openDialog();
    await act(async () => typeInto(pasteInput(dialog), request.fingerprint));
    await act(async () => {
      Array.from(dialog?.querySelectorAll("button") ?? [])
        .find((b) => b.textContent.trim() === "Approve")
        ?.click();
      await Promise.resolve();
    });
    expect(container.textContent).not.toContain("boom");
    expect(container.textContent).toContain("An unexpected error occurred.");
  });
});

describe("PendingRow", () => {
  it("shows the claimed name above the fingerprint", () => {
    act(() => {
      root.render(
        <PendingRow
          request={{
            device_id: "f".repeat(64),
            fingerprint: "aaaa-bbbb",
            name: "suzuki@mac",
            recipient: "age1pq1test",
            algorithm: "p256",
            requested_at: "not a date",
          }}
          onApprove={() => {}}
        />,
      );
    });
    expect(container.textContent).toContain("suzuki@mac (name given by the device)");
    expect(container.textContent).toContain("aaaa-bbbb");
    expect(container.textContent).not.toContain("Invalid Date");
  });
});

describe("MembersPanel removal", () => {
  it("warns that secrets already read must be rotated", () => {
    act(() => {
      root.render(
        <MembersPanel
          members={[{ ...sampleMember, self: true, manages_members: true }, sampleMember]}
          requests={[]}
          loading={false}
          error={null}
          onRefresh={() => {}}
          onApprove={async () => {}}
          onRemove={async () => {}}
          onRolesChanged={async () => {}}
          onErrorDismiss={() => {}}
        />,
      );
    });
    act(() =>
      container
        .querySelector<HTMLButtonElement>(
          `button[aria-label^="Remove: ${sampleMember.fingerprint}"]`,
        )
        ?.click(),
    );
    const dialog = openDialog();
    expect(dialog?.textContent).toContain("Change the values it has already read.");
    const describedBy = dialog?.getAttribute("aria-describedby");
    expect(container.querySelector(`[id="${describedBy ?? ""}"]`)?.textContent).toContain(
      "Change the values",
    );
  });
});

describe("MembersPanel roles", () => {
  const self = { ...sampleMember, device_id: "s".repeat(64), self: true, manages_members: true };
  const other = { ...sampleMember, fingerprint: "9999-8888-7777-6666-5555-4444-3333-2222" };

  function renderPanel(props: Partial<Parameters<typeof MembersPanel>[0]> = {}) {
    act(() => {
      root.render(
        <MembersPanel
          members={[self, other]}
          requests={[]}
          loading={false}
          error={null}
          onRefresh={() => {}}
          onApprove={async () => {}}
          onRemove={async () => {}}
          onRolesChanged={async () => {}}
          onErrorDismiss={() => {}}
          {...props}
        />,
      );
    });
  }

  const roles = [
    { name: "admin", scope: "workspace", title: { en: "Admin" }, description: {} },
    { name: "member", scope: "workspace", title: { en: "Member" }, description: {} },
    { name: "viewer", scope: "env", title: { en: "Viewer" }, description: {} },
  ];

  function roleBox(dialog: Element, title: string): HTMLInputElement | null {
    const label = Array.from(dialog.querySelectorAll("label")).find((l) =>
      l.textContent.startsWith(title),
    );
    return label?.querySelector<HTMLInputElement>('input[type="checkbox"]') ?? null;
  }

  // The fingerprint was compared when the device was approved; a role change
  // on an existing member does not ask again.
  it("gives a workspace role without asking for the fingerprint again", async () => {
    mocked.ListRoles.mockResolvedValue(roles);
    const onRolesChanged = vi.fn(async () => {});
    renderPanel({ members: [self, { ...other, roles: [{ role: "member" }] }], onRolesChanged });
    await act(async () => queryButton(`Roles: ${other.fingerprint}`)?.click());
    await settle();

    const dialog = defined(openDialog());
    // Environment roles are given on the environment, not here.
    expect(roleBox(dialog, "Viewer")).toBeNull();
    expect(roleBox(dialog, "Member")?.checked).toBe(true);
    expect(roleBox(dialog, "Admin")?.disabled).toBe(false);
    await act(async () => roleBox(dialog, "Admin")?.click());
    await settle();

    expect(mocked.SetRoles).toHaveBeenCalledWith(other.device_id, "", [
      { role: "admin", on: true },
    ]);
    expect(onRolesChanged).toHaveBeenCalled();
  });

  it("takes a role away without asking for the fingerprint", async () => {
    mocked.ListRoles.mockResolvedValue(roles);
    renderPanel({
      members: [self, { ...other, manages_members: true, roles: [{ role: "admin" }] }],
    });
    await act(async () => queryButton(`Roles: ${other.fingerprint}`)?.click());
    await settle();
    const dialog = defined(openDialog());
    await act(async () => roleBox(dialog, "Admin")?.click());
    await settle();
    expect(mocked.SetRoles).toHaveBeenCalledWith(other.device_id, "", [
      { role: "admin", on: false },
    ]);
  });

  it("offers no role changes to a device that cannot manage members", () => {
    renderPanel({ members: [{ ...self, manages_members: false }, other] });
    expect(queryButton(`Roles: ${other.fingerprint}`)).toBeNull();
  });

  it("tells a member that an admin opening enbu joins a member fork", () => {
    renderPanel({ members: [], error: displayError("control_forked") });
    expect(container.textContent).toContain("an admin of both changes opens enbu");
  });
});

/** The field an admin pastes the fingerprint they were sent into. */
function pasteInput(dialog: Element | null | undefined): HTMLInputElement | null {
  const label = Array.from(dialog?.querySelectorAll("label") ?? []).find((l) =>
    l.textContent.includes("Paste the fingerprint"),
  );
  return label ? (document.getElementById(label.htmlFor) as HTMLInputElement | null) : null;
}
