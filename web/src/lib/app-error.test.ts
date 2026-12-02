import { describe, expect, it } from "vite-plus/test";
import { AppError, displayError, formatDisplayError, listParam, toDisplayError } from "./app-error";

describe("display errors", () => {
  it("reads a list param as items and shows it as a list", () => {
    const error = displayError("file_conflict", { paths: "a, b.txt\nc.txt" });
    expect(listParam(error, "paths")).toEqual(["a, b.txt", "c.txt"]);
    expect(formatDisplayError(error, "en")).toContain("a, b.txt and c.txt");
  });

  it("localizes a known code and expands params at display time", () => {
    const error = toDisplayError(
      new AppError({
        code: "environment_not_found",
        message: "must not be displayed",
        params: { name: "dev" },
      }),
    );

    expect(formatDisplayError(error, "ja")).toBe("環境「dev」は存在しません。");
    expect(formatDisplayError(error, "en")).toBe('Environment "dev" does not exist.');
  });

  it("never displays the payload message for an unknown code", () => {
    const error = toDisplayError(
      new AppError({ code: "future_code", message: "token=secret", params: {} }),
    );

    expect(formatDisplayError(error, "ja")).toBe("予期しないエラーが発生しました。");
    expect(formatDisplayError(error, "en")).toBe("An unexpected error occurred.");
  });

  it("maps ordinary errors and malformed payloads to internal", () => {
    expect(formatDisplayError(toDisplayError(new Error("token=secret")), "ja")).toBe(
      "予期しないエラーが発生しました。",
    );
    expect(formatDisplayError(toDisplayError({ code: 42 }), "en")).toBe(
      "An unexpected error occurred.",
    );
  });

  it("keeps translation reactive to the selected locale", () => {
    const error = displayError("access_denied");
    expect(formatDisplayError(error, "ja")).toBe("アクセスが拒否されました。");
    expect(formatDisplayError(error, "en")).toBe("Access was denied.");
  });

  it("explains a name a key-value file cannot hold", () => {
    const key = String.raw`"BAD\nKEY"`;
    const error = toDisplayError(new AppError({ code: "variable_name_invalid", params: { key } }));

    expect(formatDisplayError(error, "ja")).toContain(
      `${key} は key-value ファイルの変数名として使えません`,
    );
    expect(formatDisplayError(error, "en")).toContain(
      `${key} is not a variable name a key-value file can hold`,
    );
  });

  it("preserves replacement-token characters in params", () => {
    const error = displayError("variable_not_found", { key: "$&$'$`" });

    expect(formatDisplayError(error, "en")).toBe('Variable "$&$\'$`" does not exist.');
  });
});
