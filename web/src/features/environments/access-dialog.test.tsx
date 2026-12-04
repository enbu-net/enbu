import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { container, queryButton, renderAndSettle, settle, setupDom } from "../../test/dom";
import { defined, nth } from "../../test/must";
import { AccessDialog } from "./access-dialog";
import { environmentResource } from "./access-level";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);

function member(device_id: string, roles: { role: string; env?: string }[], self = false) {
  return {
    device_id,
    fingerprint: device_id.toUpperCase(),
    name: device_id,
    algorithm: "p256",
    recipient: "r",
    self,
    manages_members: false,
    roles,
  };
}

function select(id: string): HTMLSelectElement {
  return defined(container.querySelector<HTMLSelectElement>(`#access-${id}`));
}

async function choose(element: HTMLSelectElement, value: string) {
  await act(async () => {
    element.value = value;
    element.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await settle();
}

describe("AccessDialog", () => {
  it("names an environment by its incarnation", () => {
    expect(environmentResource({ name: "prod", current: false, incarnation: "abc" })).toBe(
      "secrets/abc",
    );
    expect(environmentResource({ name: "default", current: true })).toBe("secrets/default");
  });

  it("restricts an environment to the chosen members", async () => {
    const onChanged = vi.fn(async () => {});
    await renderAndSettle(
      <AccessDialog
        environment={{ name: "staging", current: false, incarnation: "s1" }}
        onChanged={onChanged}
        onClose={() => {}}
      />,
    );
    expect(container.querySelector('[data-testid="access-members"]')).toBeNull();

    const chosen = nth(
      container.querySelectorAll<HTMLInputElement>('input[name="access-scope"]'),
      1,
    );
    await act(async () => chosen.click());
    await settle();

    expect(mocked.RestrictEnvironment).toHaveBeenCalledWith("staging", true);
    expect(onChanged).toHaveBeenCalled();
  });

  it("shows each member's level and changes it", async () => {
    mocked.ListMembers.mockResolvedValue([
      member("me", [{ role: "editor", env: "secrets/s1" }], true),
      member("bob", [{ role: "viewer", env: "secrets/s1" }]),
      member("eve", [{ role: "editor", env: "secrets/other" }]),
    ]);
    const onClose = vi.fn();
    await renderAndSettle(
      <AccessDialog
        environment={{ name: "staging", current: false, incarnation: "s1", restricted: true }}
        onChanged={async () => {}}
        onClose={onClose}
      />,
    );

    expect(select("me").value).toBe("editor");
    expect(select("bob").value).toBe("viewer");
    expect(select("eve").value).toBe("none");

    await choose(select("bob"), "editor");
    expect(mocked.SetRoles).toHaveBeenCalledTimes(1);
    expect(mocked.SetRoles).toHaveBeenCalledWith("bob", "staging", [
      { role: "viewer", on: false },
      { role: "editor", on: true },
    ]);

    mocked.SetRoles.mockClear();
    await choose(select("eve"), "viewer");
    expect(mocked.SetRoles).toHaveBeenCalledTimes(1);
    expect(mocked.SetRoles).toHaveBeenCalledWith("eve", "staging", [{ role: "viewer", on: true }]);

    await act(async () => queryButton("Done")?.click());
    expect(onClose).toHaveBeenCalled();
  });
});
