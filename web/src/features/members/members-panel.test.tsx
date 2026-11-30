import { describe, expect, it, vi } from "vite-plus/test";
import { act } from "react-dom/test-utils";
import { displayError } from "../../lib/app-error";
import { container, openDialog, queryButton, root, setupDom, typeInto } from "../../test/dom";
import { MemberAvatar, MemberRow, MembersPanel, PendingRow } from "./members-panel";

setupDom();

const sampleMember = {
  device_id: "d".repeat(64),
  fingerprint: "abcd-efgh-ijkl-mnop-qrst",
  name: "",
  recipient: "age1pq1test",
  algorithm: "p256",
  admin: false,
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
      root.render(
        <>
          <MemberRow member={sampleMember} />
        </>,
      );
    });
    expect(container.textContent).toContain("abcd-efgh-ijkl-mnop-qrst");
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
            member={{ ...sampleMember, fingerprint: "self-self", self: true, admin: true }}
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
        <>
          <MembersPanel
            members={[]}
            requests={[]}
            loading={true}
            error={null}
            onSync={() => {}}
            onApprove={async () => {}}
            onRemove={async () => {}}
            onSetAdmin={async () => {}}
            onErrorDismiss={() => {}}
          />
        </>,
      );
    });
    const status = container.querySelector('[role="status"]');
    expect(status).toBeTruthy();
  });
});

describe("MembersPanel actions", () => {
  it("delegates member sync and error dismissal", async () => {
    const onSync = vi.fn();
    const onErrorDismiss = vi.fn();
    act(() => {
      root.render(
        <>
          <MembersPanel
            members={[]}
            requests={[]}
            loading={false}
            error={displayError("internal")}
            onSync={onSync}
            onApprove={async () => {}}
            onRemove={async () => {}}
            onSetAdmin={async () => {}}
            onErrorDismiss={onErrorDismiss}
          />
        </>,
      );
    });
    act(() => queryButton("Sync")?.click());
    expect(onSync).toHaveBeenCalledTimes(1);
    act(() => container.querySelector<HTMLButtonElement>('button[aria-label="Close"]')?.click());
    expect(onErrorDismiss).toHaveBeenCalledTimes(1);
  });
});

describe("MembersPanel approval", () => {
  const request = {
    device_id: "e".repeat(64),
    fingerprint: "1111-2222-3333-4444-5555",
    name: "",
    recipient: "age1pq1test",
    algorithm: "ed25519",
    requested_at: "2026-10-06T09:30:00Z",
  };

  function renderPanel(props: Partial<Parameters<typeof MembersPanel>[0]> = {}) {
    act(() => {
      root.render(
        <>
          <MembersPanel
            members={[{ ...sampleMember, self: true, admin: true }, sampleMember]}
            requests={[request]}
            loading={false}
            error={null}
            onSync={() => {}}
            onApprove={async () => {}}
            onRemove={async () => {}}
            onSetAdmin={async () => {}}
            onErrorDismiss={() => {}}
            {...props}
          />
        </>,
      );
    });
  }

  it("lists devices that are waiting for approval", () => {
    renderPanel();
    expect(container.textContent).toContain("Waiting for approval");
    expect(container.textContent).toContain(request.fingerprint);
    expect(queryButton("Approve")).toBeTruthy();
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
      (b) => b.textContent?.trim() === "Approve",
    );
    expect(confirm?.hasAttribute("disabled")).toBe(true);
    act(() => confirm?.click());
    expect(onApprove).not.toHaveBeenCalled();

    const paste = pasteInput(dialog);
    // Another device's fingerprint never enables approval.
    await act(async () => typeInto(paste, "9999-2222-3333-4444-5555"));
    expect(dialog?.textContent).toContain("Do not approve it.");
    expect(confirm?.hasAttribute("disabled")).toBe(true);
    // What a chat app made of the right one does.
    await act(async () => typeInto(paste, " 1111 2222 3333 4444 5555\n".toUpperCase()));
    expect(dialog?.textContent).toContain("The fingerprint matches.");
    expect(confirm?.hasAttribute("disabled")).toBe(false);
    await act(async () => {
      confirm?.click();
      await Promise.resolve();
    });
    expect(onApprove).toHaveBeenCalledWith(request.device_id, "");
    expect(openDialog()).toBeNull();
  });

  it("lets the admin name the member and warns about a name already in use", async () => {
    const onApprove = vi.fn(async () => {});
    renderPanel({
      onApprove,
      members: [{ ...sampleMember, self: true, admin: true, name: "Kota" }],
      requests: [{ ...request, name: "kota" }],
    });
    act(() => queryButton("Approve")?.click());
    const dialog = openDialog();
    const input = dialog?.querySelector<HTMLInputElement>("input:not([type])")!;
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
      (b) => b.textContent?.trim() === "Approve",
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
    renderPanel({ members: [{ ...sampleMember, self: true, admin: false }] });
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
        .find((b) => b.textContent?.trim() === "Approve")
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
        <>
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
          />
        </>,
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
        <>
          <MembersPanel
            members={[{ ...sampleMember, self: true, admin: true }, sampleMember]}
            requests={[]}
            loading={false}
            error={null}
            onSync={() => {}}
            onApprove={async () => {}}
            onRemove={async () => {}}
            onSetAdmin={async () => {}}
            onErrorDismiss={() => {}}
          />
        </>,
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
    expect(dialog?.textContent).toContain("Rotate secrets it has already read.");
    const describedBy = dialog?.getAttribute("aria-describedby");
    expect(container.querySelector(`[id="${describedBy ?? ""}"]`)?.textContent).toContain("Rotate");
  });
});

describe("MembersPanel admin rights", () => {
  const self = { ...sampleMember, device_id: "s".repeat(64), self: true, admin: true };
  const other = { ...sampleMember, fingerprint: "9999-8888-7777-6666-5555" };

  function renderPanel(props: Partial<Parameters<typeof MembersPanel>[0]> = {}) {
    act(() => {
      root.render(
        <>
          <MembersPanel
            members={[self, other]}
            requests={[]}
            loading={false}
            error={null}
            onSync={() => {}}
            onApprove={async () => {}}
            onRemove={async () => {}}
            onSetAdmin={async () => {}}
            onErrorDismiss={() => {}}
            {...props}
          />
        </>,
      );
    });
  }

  it("grants admin only after the fingerprint is confirmed", async () => {
    const onSetAdmin = vi.fn(async () => {});
    renderPanel({ onSetAdmin });
    act(() => queryButton(`Make admin: ${other.fingerprint}`)?.click());

    const dialog = openDialog()!;
    expect(dialog.querySelector('[data-testid="fingerprint"]')?.textContent).toBe(
      other.fingerprint,
    );
    await act(async () =>
      dialog.querySelector<HTMLInputElement>('input[type="checkbox"]')?.click(),
    );
    await act(async () => {
      Array.from(dialog.querySelectorAll("button"))
        .find((b) => b.textContent?.trim() === "Make admin")
        ?.click();
      await Promise.resolve();
    });
    expect(onSetAdmin).toHaveBeenCalledWith(other.device_id, true);
  });

  it("revokes admin directly", async () => {
    const onSetAdmin = vi.fn(async () => {});
    renderPanel({ members: [self, { ...other, admin: true }], onSetAdmin });
    await act(async () => queryButton(`Revoke admin: ${other.fingerprint}`)?.click());
    expect(onSetAdmin).toHaveBeenCalledWith(other.device_id, false);
  });

  it("offers no admin changes to a member that is not an admin", () => {
    renderPanel({ members: [{ ...self, admin: false }, other] });
    expect(queryButton(`Make admin: ${other.fingerprint}`)).toBeNull();
  });

  it("tells a member that an admin opening enbu joins a member fork", () => {
    renderPanel({ members: [], error: displayError("control_forked") });
    expect(container.textContent).toContain("an admin of both changes opens enbu");
  });
});

/** The field an admin pastes the fingerprint they were sent into. */
function pasteInput(dialog: Element | null | undefined): HTMLInputElement | null {
  const label = Array.from(dialog?.querySelectorAll("label") ?? []).find((l) =>
    l.textContent?.includes("Paste the fingerprint"),
  );
  return label ? (document.getElementById(label.htmlFor) as HTMLInputElement | null) : null;
}
