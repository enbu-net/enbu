import { UpdateMethod, type UpdateStatus } from "../../lib/types";

/** The Homebrew cask of the desktop app (enbu-net/homebrew-tap). */
export const homebrewCommand = "brew upgrade --cask enbu-desktop";

export type UpdateAdvice = "install" | "homebrew" | "system_package" | "manual";

/**
 * What an update means for this installation, by who updates it: the app
 * itself, Homebrew, the system's package manager, the person (an app they
 * cannot overwrite), or nobody (an editor extension or a development build).
 */
export function updateAdvice(status: UpdateStatus): UpdateAdvice | null {
  if (!status.available) return null;
  switch (status.method) {
    case UpdateMethod.MethodSelf:
      return "install";
    case UpdateMethod.MethodHomebrew:
      return "homebrew";
    case UpdateMethod.MethodSystemPackage:
      return "system_package";
    case UpdateMethod.MethodManual:
      return "manual";
    case UpdateMethod.MethodEditor:
    case UpdateMethod.MethodDevelopment:
    case UpdateMethod.$zero:
      return null;
  }
}
