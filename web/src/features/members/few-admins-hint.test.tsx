import { describe, expect, it } from "vite-plus/test";
import { act } from "react";
import { container, root, setupDom } from "../../test/dom";
import { FewAdminsHint } from "./few-admins-hint";

setupDom();

function member(id: string, admin: boolean) {
  return {
    device_id: id.repeat(64),
    fingerprint: "abcd-ef01-2345-6789-abcd-ef01-2345-6789",
    name: "",
    recipient: "age1pq1test",
    algorithm: "p256",
    manages_members: admin,
    roles: [],
    self: false,
  };
}

describe("FewAdminsHint", () => {
  it("recommends three admins while there are one or two", () => {
    for (const admins of [1, 2]) {
      const members = [member("m", false)];
      for (let i = 0; i < admins; i++) members.push(member(String(i), true));
      act(() => {
        root.render(<FewAdminsHint members={members} />);
      });
      expect(container.querySelector('[role="note"]')?.textContent).toContain("three admins");
    }
  });

  it("warns a lone device that losing it loses everything", () => {
    act(() => {
      root.render(<FewAdminsHint members={[member("a", true)]} />);
    });
    expect(container.querySelector('[role="note"]')?.textContent).toContain("nobody can");
  });

  it("stays quiet with three admins or none known", () => {
    for (const members of [
      [member("a", true), member("b", true), member("c", true)],
      [member("m", false)],
    ]) {
      act(() => {
        root.render(<FewAdminsHint members={members} />);
      });
      expect(container.querySelector('[role="note"]')).toBeNull();
    }
  });
});
