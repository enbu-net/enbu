import type { EnvInfo, MemberInfo } from "../../lib/types";

/** What a member may do with one environment, as the default policy's roles give it. */
export const levels = ["none", "viewer", "editor"] as const;
export type Level = (typeof levels)[number];

const resourcePrefix = "secrets/";

/** The resource an environment's roles name. */
export function environmentResource(env: EnvInfo): string {
  return resourcePrefix + (env.incarnation || env.name);
}

export function levelOf(member: MemberInfo, resource: string): Level {
  const roles = member.roles.filter((r) => r.env === resource).map((r) => r.role);
  if (roles.includes("editor")) return "editor";
  if (roles.includes("viewer")) return "viewer";
  return "none";
}

/** The role changes that take a member from one level to another: take the old, give the new. */
export function levelChanges(from: Level, to: Level): { role: string; on: boolean }[] {
  if (from === to) return [];
  return [
    ...(from === "none" ? [] : [{ role: from, on: false }]),
    ...(to === "none" ? [] : [{ role: to, on: true }]),
  ];
}
