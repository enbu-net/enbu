import { defineConfig } from "vite-plus";

export default defineConfig({
  // The extension host loads one CommonJS file; vscode is provided at runtime.
  pack: {
    entry: ["src/extension.ts"],
    format: ["cjs"],
    platform: "node",
    target: "node20",
    outDir: "dist",
    deps: { neverBundle: ["vscode"] },
    sourcemap: true,
  },
  fmt: {
    ignorePatterns: ["bin/**", "dist/**", "media/**", "tsconfig.json"],
  },
  lint: {
    ignorePatterns: ["bin/**", "dist/**", "media/**"],
    options: {
      typeAware: true,
      typeCheck: true,
    },
    plugins: ["typescript", "oxc"],
    rules: {
      "typescript/no-floating-promises": "error",
      // No any, written or inferred: values from enbu and the webview are checked into types.
      "typescript/no-explicit-any": "error",
      "typescript/no-unsafe-argument": "error",
      "typescript/no-unsafe-assignment": "error",
      "typescript/no-unsafe-call": "error",
      "typescript/no-unsafe-function-type": "error",
      "typescript/no-unsafe-member-access": "error",
      "typescript/no-unsafe-return": "error",
      "typescript/no-unsafe-type-assertion": "error",
      "vite-plus/prefer-vite-plus-imports": "error",
    },
    overrides: [
      {
        files: ["**/*.test.ts"],
        rules: {
          // Fixtures stand in for partial objects.
          "typescript/no-unsafe-type-assertion": "off",
          "typescript/unbound-method": "off",
        },
      },
      {
        // Command-line scripts are untyped JavaScript.
        files: ["scripts/**/*.mjs"],
        rules: {
          "typescript/no-unsafe-argument": "off",
          "typescript/no-unsafe-assignment": "off",
          "typescript/no-unsafe-call": "off",
          "typescript/no-unsafe-member-access": "off",
          "typescript/no-unsafe-return": "off",
        },
      },
    ],
    jsPlugins: [
      {
        name: "vite-plus",
        specifier: "vite-plus/oxlint-plugin",
      },
    ],
  },
  test: {
    environment: "node",
  },
});
