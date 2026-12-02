import { Service } from "../bindings/github.com/enbu-net/enbu/desktop";
import { AppError, asPayload, createAppError } from "./app-error";
import { isRecord } from "./guards";
import { host } from "./host";
// In a VS Code webview the bindings reach the service through the extension host.
// oxlint-disable-next-line import/no-unassigned-import -- loaded for that side effect
import "./platform";

type DesktopService = typeof Service;

/**
 * Everything the UI asks of enbu: the methods of the Go desktop.Service, by
 * their Go names and with their Go parameters. The desktop app calls them
 * through the generated Wails bindings, a VS Code webview through the same
 * bindings over the extension host (see platform.ts), and the browser preview
 * calls an in-memory mock. A new operation is a method of desktop.Service, the
 * regenerated bindings (`task gui/bindings`), and one in the mock.
 */
export type Backend = {
  [K in keyof DesktopService]: (
    ...args: Parameters<DesktopService[K]>
  ) => Promise<Awaited<ReturnType<DesktopService[K]>>>;
};

/** The desktop service's methods, by their Go names. */
export type ServiceMethod = keyof Backend;

/**
 * A failed call rejects with the error's AppError payload as its cause (see
 * desktop.ErrorPayload). Anything else, such as a binding missing in an
 * outdated build, becomes an internal error; the details go to the console.
 */
export function toAppError(err: unknown): AppError {
  if (err instanceof AppError) return err;
  const payload = isRecord(err) ? asPayload(err.cause) : undefined;
  if (payload) return new AppError(payload);
  console.error("desktop call failed", err);
  return createAppError("internal");
}

/** The generated bindings, rejecting with an AppError. */
export function serviceBackend(service: DesktopService): Backend {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the same methods by the same names
  return Object.fromEntries(
    Object.entries(service).map(([name, method]) => [
      name,
      async (...args: unknown[]) => {
        try {
          // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- each binding takes its own arguments, passed through unchanged
          return await (method as (...args: unknown[]) => PromiseLike<unknown>)(...args);
        } catch (err) {
          throw toAppError(err);
        }
      },
    ]),
  ) as Backend;
}

/**
 * A backend whose methods load another one on their first call: the preview
 * loads its in-memory mock this way, so the desktop and VS Code builds never
 * load it.
 */
export function lazyBackend(names: string[], load: () => Promise<Backend>): Backend {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the same methods by the same names
  return Object.fromEntries(
    names.map((name) => [
      name,
      async (...args: unknown[]) => {
        // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- names are the loaded backend's own methods
        const loaded = (await load()) as unknown as Record<string, (...a: unknown[]) => unknown>;
        const method = loaded[name];
        if (!method) throw createAppError("internal");
        return method(...args);
      },
    ]),
  ) as Backend;
}

export const backend: Backend =
  host === "preview"
    ? lazyBackend(Object.keys(Service), async () => (await import("./mock-backend")).mockBackend)
    : serviceBackend(Service);
