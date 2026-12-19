import { act } from "react";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { OAuthState } from "../../lib/types";
import type { Session } from "../../lib/session";
import { container, queryButton, root, setupDom, withSession } from "../../test/dom";
import { defined } from "../../test/must";
import { SignIn } from "./sign-in";
import { m } from "../../paraglide/messages";
import { setLocale } from "../../paraglide/runtime";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);

function renderSignIn(session: Partial<Session> = {}) {
  act(() => {
    root.render(
      <>
        {withSession(<SignIn />, {
          status: { authenticated: false, workspace_configured: false },
          ...session,
        })}
      </>,
    );
  });
}

async function connect() {
  await act(async () => {
    queryButton("Connect with GitHub")?.click();
    await Promise.resolve();
  });
}

describe("SignIn", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    mocked.StartOAuthLogin.mockReset();
    mocked.GetOAuthLoginStatus.mockReset();
    mocked.CancelOAuthLogin.mockClear();
    mocked.StartOAuthLogin.mockResolvedValue({
      session_id: "session",
      expires_at: new Date(Date.now() + 60_000).toISOString(),
      user_code: "ABCD-1234",
      verification_uri: "https://github.com/login/device",
    });
  });

  it("says why GHCR needs the sign-in; the selectors live in the settings", () => {
    renderSignIn();

    expect(queryButton("Connect with GitHub")).toBeTruthy();
    expect(container.querySelector("h1")?.textContent).toBe("Sign in to GitHub");
    expect(container.textContent).toContain("GitHub Container Registry (GHCR), which it suggests");
    expect(container.querySelector("#theme-select")).toBeNull();
    expect(container.querySelector("#language-select")).toBeNull();
  });

  it("shows the Japanese authentication label in Japanese", async () => {
    await setLocale("ja", { reload: false });
    renderSignIn();

    expect(queryButton("GitHub認証")).toBeTruthy();
    await setLocale("en", { reload: false });
  });

  it("reloads the session once the browser finishes signing in", async () => {
    const refresh = vi.fn(async () => {});
    const reloadRepo = vi.fn(async () => {});
    mocked.GetOAuthLoginStatus.mockResolvedValue({
      state: OAuthState.OAuthSuccess,
      username: "octo",
    });
    renderSignIn({ refresh, reloadRepo });

    await connect();
    await act(async () => vi.advanceTimersByTimeAsync(1000));

    expect(mocked.GetOAuthLoginStatus).toHaveBeenCalledWith("session");
    expect(refresh).toHaveBeenCalledWith({ force: true, invalidate: true });
    expect(reloadRepo).toHaveBeenCalledTimes(1);
    expect(queryButton("Connect with GitHub")).toBeTruthy();
  });

  it("shows a terminal error when OAuth status polling rejects", async () => {
    mocked.GetOAuthLoginStatus.mockRejectedValue(new Error("poll failed"));
    renderSignIn();

    await connect();
    await act(async () => vi.advanceTimersByTimeAsync(1000));

    expect(container.textContent).toContain("An unexpected error occurred");
    expect(container.textContent).not.toContain("poll failed");
    expect(queryButton("Try again")).toBeTruthy();
  });

  it("starts a fresh OAuth session when retrying an expired login", async () => {
    mocked.GetOAuthLoginStatus.mockResolvedValueOnce({ state: OAuthState.OAuthExpired });
    renderSignIn();

    await connect();
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    mocked.StartOAuthLogin.mockResolvedValueOnce({
      session_id: "retry-session",
      expires_at: new Date(Date.now() + 60_000).toISOString(),
      user_code: "EFGH-5678",
      verification_uri: "https://github.com/login/device",
    });
    mocked.GetOAuthLoginStatus.mockResolvedValueOnce({ state: OAuthState.OAuthPending });

    await act(async () => defined(queryButton("Try again")).click());
    expect(mocked.StartOAuthLogin).toHaveBeenCalledTimes(2);
    await act(async () => vi.advanceTimersByTimeAsync(1000));
    expect(mocked.GetOAuthLoginStatus).toHaveBeenLastCalledWith("retry-session");
  });

  it.each([false, true])(
    "blocks concurrent retry while cancelling (cancel fails: %s)",
    async (fails) => {
      const cancel: { finish?: () => void } = {};
      mocked.CancelOAuthLogin.mockReturnValueOnce(
        new Promise<void>((resolve, reject) => {
          cancel.finish = () => {
            if (fails) reject(createAppError("network_unreachable"));
            else resolve();
          };
        }),
      );
      mocked.GetOAuthLoginStatus.mockResolvedValueOnce({ state: OAuthState.OAuthExpired });
      renderSignIn();
      await connect();
      await act(async () => vi.advanceTimersByTimeAsync(1000));

      const cancelButton = defined(queryButton(m.auth_cancel()));
      const retry = defined(queryButton(m.auth_tryAgain()));
      await act(async () => {
        cancelButton.click();
        retry.click();
        cancelButton.click();
      });
      expect(mocked.CancelOAuthLogin).toHaveBeenCalledExactlyOnceWith("session");
      expect(mocked.StartOAuthLogin).toHaveBeenCalledTimes(1);
      expect(cancelButton.disabled).toBe(true);
      expect(retry.disabled).toBe(true);

      await act(async () => defined(cancel.finish)());
      expect(queryButton(m.auth_connect()) !== null).toBe(!fails);
      expect(container.textContent.includes(m.error_network_unreachable())).toBe(fails);
      expect(queryButton(m.auth_cancel())?.disabled ?? null).toBe(fails ? false : null);
      expect(queryButton(m.auth_tryAgain())?.disabled ?? null).toBe(fails ? false : null);
      if (fails) await act(async () => retry.click());
      expect(mocked.StartOAuthLogin).toHaveBeenCalledTimes(fails ? 2 : 1);
    },
  );

  it("cancels and resets a pending OAuth login", async () => {
    mocked.GetOAuthLoginStatus.mockResolvedValue({ state: OAuthState.OAuthPending });
    renderSignIn();

    await connect();
    expect(container.textContent).toContain("ABCD-1234");
    expect(container.textContent).toContain("https://github.com/login/device");
    await act(async () => {
      queryButton("Cancel")?.click();
      await Promise.resolve();
    });

    expect(mocked.CancelOAuthLogin).toHaveBeenCalledWith("session");
    expect(queryButton("Connect with GitHub")).toBeTruthy();
  });

  it("shows why sign-in could not start", async () => {
    mocked.StartOAuthLogin.mockRejectedValue(new Error("no network"));
    renderSignIn();

    await connect();

    expect(container.textContent).toContain("An unexpected error occurred");
    expect(container.textContent).not.toContain("no network");
  });
});
