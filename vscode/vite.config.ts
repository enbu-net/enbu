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
    plugins: ["typescript", "oxc", "import", "unicorn", "promise", "vitest"],
    categories: { correctness: "error", suspicious: "error", perf: "error" },
    rules: {
      // Same choices as web/vite.config.ts.
      "typescript/consistent-return": "off",
      // A webview's postMessage takes no target origin.
      "unicorn/require-post-message-target-origin": "off",
      "vitest/require-mock-type-parameters": "off",
      "vitest/valid-expect": ["error", { maxArgs: 2 }],
      "import/no-cycle": "error",
      "import/no-self-import": "error",
      "typescript/no-floating-promises": "error",
      "typescript/await-thenable": "error",
      "typescript/consistent-type-imports": ["error", { disallowTypeAnnotations: false }],
      "typescript/no-base-to-string": "error",
      "typescript/no-deprecated": "error",
      "typescript/no-misused-promises": "error",
      "typescript/no-non-null-assertion": "error",
      "typescript/no-unnecessary-condition": "error",
      "typescript/no-unnecessary-type-assertion": "error",
      "typescript/only-throw-error": "error",
      "typescript/prefer-nullish-coalescing": [
        "error",
        { ignorePrimitives: { string: true, boolean: true } },
      ],
      "typescript/prefer-optional-chain": "error",
      "typescript/prefer-promise-reject-errors": "error",
      "typescript/restrict-template-expressions": "error",
      "typescript/return-await": "error",
      "typescript/strict-boolean-expressions": [
        "error",
        { allowNullableString: true, allowNullableBoolean: true },
      ],
      "typescript/switch-exhaustiveness-check": "error",
      "typescript/use-unknown-in-catch-callback-variable": "error",
      eqeqeq: "error",
      "no-param-reassign": "error",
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
        // The same size limits as web/: 300 lines a file, 500 for tests.
        files: ["src/**/*.ts"],
        rules: {
          "max-lines": ["error", { max: 300, skipBlankLines: true, skipComments: true }],
          "max-lines-per-function": [
            "error",
            { max: 150, skipBlankLines: true, skipComments: true },
          ],
          complexity: ["error", { max: 20 }],
          "max-depth": ["error", { max: 4 }],
        },
      },
      {
        files: ["src/**/*.test.ts", "scripts/**"],
        rules: {
          "max-lines": ["error", { max: 500, skipBlankLines: true, skipComments: true }],
          "max-lines-per-function": "off",
          complexity: "off",
          "no-await-in-loop": "off",
          "unicorn/consistent-function-scoping": "off",
        },
      },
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
          "typescript/strict-boolean-expressions": "off",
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
