import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import type { RepoInfo } from "../../lib/types";
import { repositoryName, shortRepositoryName, uniqueRepositories } from "./repository-list";

const repo = (path: string) => ({ path }) as RepoInfo;

describe("uniqueRepositories", () => {
  it("lists each path once, first come first kept, letter case apart", () => {
    fc.assert(
      fc.property(fc.array(fc.constantFrom("/a", "/A", "/b", "/山田")), (paths) => {
        const listed = uniqueRepositories(paths.map(repo)).map((item) => item.path);
        expect(listed).toEqual([...new Set(paths)]);
      }),
    );
  });
});

describe("repositoryName", () => {
  it("names a GitHub repository owner/repo, else by its path", () => {
    expect(repositoryName({ path: "/x", owner: "acme", repo: "app" } as RepoInfo)).toBe("acme/app");
    expect(repositoryName(repo("/x"))).toBe("/x");
  });
});

describe("shortRepositoryName", () => {
  it("names a GitHub repository by owner/repo and any other by its folder", () => {
    expect(shortRepositoryName({ path: "/x", owner: "acme", repo: "app" } as RepoInfo)).toBe(
      "acme/app",
    );
    expect(shortRepositoryName(repo("/home/kota/secrets/"))).toBe("secrets");
  });
});
