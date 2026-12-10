import { host, type Host } from "./host";
import { openURL } from "./platform";

export type { Host };

/** Where the UI runs, for views that word or show things per host. */
export function useHost(): Host {
  return host;
}

/** Opens a link in the host's browser. */
export function useOpenURL(): (url: string) => void {
  return openURL;
}
