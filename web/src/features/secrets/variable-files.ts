import type { VariableItem, VariablesResponse } from "../../lib/types";

/**
 * The key-value files a person can pick on the variables screen: every file
 * of the environment that reads as KEY=VALUE lines, by path, and the
 * environment's .env file, which the first variable creates, when it has none.
 */
export function variableFileChoices(variables: VariablesResponse | null): string[] {
  if (!variables) return [];
  const paths = variables.files.map((file) => file.path);
  if (variables.output && !paths.includes(variables.output)) paths.push(variables.output);
  return paths.toSorted((a, b) => a.localeCompare(b));
}

/**
 * The file the screen shows: the one picked while the environment still
 * offers it, else the environment's .env file, else the first choice.
 */
export function shownVariableFile(picked: string, variables: VariablesResponse | null): string {
  const choices = variableFileChoices(variables);
  if (choices.includes(picked)) return picked;
  if (variables?.output && choices.includes(variables.output)) return variables.output;
  return choices[0] ?? "";
}

/** The variables of the file at path, none when the environment has no such file yet. */
export function variablesOf(variables: VariablesResponse | null, path: string): VariableItem[] {
  return variables?.files.find((file) => file.path === path)?.variables ?? [];
}
