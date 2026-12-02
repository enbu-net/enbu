import { describe, expect, it } from "vite-plus/test";
import fc from "fast-check";
import { shownVariableFile, variableFileChoices, variablesOf } from "./variable-files";

const response = (paths: string[], output = ".env") => ({
  environment: "default",
  output,
  files: paths.map((path) => ({ path, variables: [{ key: "K", value: path }] })),
});

describe("variable files", () => {
  it("offers every key-value file and the .env file to start", () => {
    expect(variableFileChoices(response(["config/app.env"]))).toEqual([".env", "config/app.env"]);
    expect(variableFileChoices(response([".env", "b.conf"]))).toEqual([".env", "b.conf"]);
    expect(variableFileChoices(null)).toEqual([]);
  });

  it("keeps the picked file while it is offered, else falls back to the .env file", () => {
    const vars = response([".env", "config/app.env"]);
    expect(shownVariableFile("config/app.env", vars)).toBe("config/app.env");
    expect(shownVariableFile("gone.env", vars)).toBe(".env");
    expect(shownVariableFile("", null)).toBe("");
  });

  it("reads the variables of the shown file only", () => {
    const vars = response([".env", "config/app.env"]);
    expect(variablesOf(vars, "config/app.env")).toEqual([{ key: "K", value: "config/app.env" }]);
    expect(variablesOf(vars, "missing")).toEqual([]);
  });

  it("always shows one of the choices", () => {
    fc.assert(
      fc.property(fc.uniqueArray(fc.string({ minLength: 1 })), fc.string(), (paths, picked) => {
        const vars = response(paths);
        expect(variableFileChoices(vars)).toContain(shownVariableFile(picked, vars));
      }),
    );
  });
});
