import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { RouterProvider, createMemoryHistory, createRouter } from "@tanstack/react-router";
import { routeTree } from "./routeTree.gen";
import { host } from "./lib/host";
import { installExternalLinkHandling, onNativeDisplayClose, pageLoaded } from "./lib/platform";
import {
  initializeSettingsPersistence,
  startTextSize,
  prepareSettingsClose,
  cancelSettingsClose,
  defaultSettings,
} from "./lib/settings";
import { backend } from "./lib/backend";
import { startTheme } from "./lib/theme";
import { getLocale } from "./paraglide/runtime";
import "./app.css";

// A VS Code webview has no address to keep the route in, and its assets load
// from a relative base, so the router keeps its history in memory there.
const router = createRouter(
  host === "vscode"
    ? { routeTree, history: createMemoryHistory({ initialEntries: ["/"] }) }
    : { routeTree, basepath: import.meta.env.BASE_URL },
);

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

let nativeClosing = false;
async function completeNativeClose() {
  if (nativeClosing) return;
  nativeClosing = true;
  document.documentElement.inert = true;
  try {
    if (await backend.CompleteDisplayCloseFlush(await prepareSettingsClose())) return;
  } catch (err) {
    console.error("closing settings flush failed", err);
  }
  document.documentElement.inert = false;
  cancelSettingsClose();
  nativeClosing = false;
}

function start() {
  if (host === "desktop" && window.location.pathname !== "/setup") {
    onNativeDisplayClose(() => {
      void completeNativeClose();
    });
    void initializeSettingsPersistence({
      load: async () => {
        await pageLoaded();
        await backend.EnableDisplayCloseFlush();
        const result = await backend.GetDisplayPreferences();
        return result.found ? result.preferences : null;
      },
      setBusy: backend.SetDisplayPreferencesBusy,
      save: (previous, next) =>
        backend.SaveDisplayPreferences(
          { found: previous !== null, preferences: previous ?? defaultSettings },
          next,
        ),
    });
  }
  installExternalLinkHandling();
  // Switching the language reloads the page, so the document language is set once:
  // screen readers pronounce by it and browsers pick CJK glyphs by it.
  document.documentElement.lang = getLocale();
  // Before the first render, so the page never shows the other theme first.
  startTheme();
  startTextSize();
  // The Windows setup program's window draws the Mica backdrop behind the page
  // (desktop/wails/setup.go), so the page lets it show through (app.css).
  if (host === "desktop" && window.location.pathname === "/setup") {
    document.documentElement.dataset.window = "setup";
  }

  const rootElement = document.getElementById("root");
  if (!rootElement) throw new Error("index.html has no #root");
  createRoot(rootElement).render(
    <StrictMode>
      <RouterProvider router={router} />
    </StrictMode>,
  );
}
start();
