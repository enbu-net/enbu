import { describe, expect, it } from "vite-plus/test";
import { AppError, displayError, formatDisplayError, toDisplayError } from "./app-error";

describe("display errors", () => {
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
  it("keeps punctuation and spaces in the path shown by a file error", () => {
    const path = "folder/file & data";
    expect(formatDisplayError(displayError("file_path_invalid", { path }), "en")).toContain(path);
  });
});
