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

  it("explains a secret name that cannot be pulled into .env", () => {
    const key = String.raw`"BAD\nKEY"`;
    const error = toDisplayError(new AppError({ code: "secret_name_invalid", params: { key } }));

    expect(formatDisplayError(error, "ja")).toContain(
      `シークレット名 ${key} は .env に書き出せません`,
    );
    expect(formatDisplayError(error, "en")).toContain(
      `Secret name ${key} cannot be written to .env`,
    );
  });

  it("preserves replacement-token characters in params", () => {
    const error = displayError("secret_not_found", { key: "$&$'$`" });

    expect(formatDisplayError(error, "en")).toBe('Secret "$&$\'$`" does not exist.');
  });
});
