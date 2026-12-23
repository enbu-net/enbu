import type { RepoInfo } from "./types";

export const mockSignInAccount = "mona";
export const mockRepoHistory: RepoInfo[] = [
  {
    path: "/demo/enbu",
    has_remote: true,
    owner: "enbu-net",
    repo: "enbu",
    artifact: "preview",
    workspace_id: "preview-workspace",
    storage: "oci://ghcr.io/enbu-net/enbu-enbu",
  },
  { path: "/demo/new", has_remote: false },
];

/** The preview's default installation folder. */
export const defaultSetupDirectory = "C:\\Users\\you\\AppData\\Local\\Programs\\enbu";

export const mock: {
  selectedRepoPath: string;
  accounts: string[];
  currentAccount: string;
  signIn: { session: string; polls: number } | null;
  signInCount: number;
  setupInstalled: boolean;
  /** Where the preview's setup program installs. */
  setupDirectory: string;
} = {
  selectedRepoPath: mockRepoHistory[0]?.path ?? "",
  accounts: ["octocat", "yashikota"],
  currentAccount: "yashikota",
  signIn: null,
  signInCount: 0,
  setupInstalled: false,
  setupDirectory: defaultSetupDirectory,
};
