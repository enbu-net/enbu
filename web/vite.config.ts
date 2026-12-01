import { defineConfig, lazyPlugins } from "vite-plus";
import { resolve } from "path";

const loadPlugins = async () => {
  const [{ TanStackRouterVite }, { default: react }, { paraglideVitePlugin }] = await Promise.all([
    import("@tanstack/router-plugin/vite"),
    import("@vitejs/plugin-react"),
    import("@inlang/paraglide-js"),
  ]);

  return [
    // Each route loads its screen when it first shows.
    TanStackRouterVite({ autoCodeSplitting: true }),
    react(),
    // Keep these options in step with the compile in package.json's prepare script.
    paraglideVitePlugin({
      project: "./project.inlang",
      outdir: "./src/paraglide",
      strategy: ["localStorage", "preferredLanguage", "baseLocale"],
      emitTsDeclarations: true,
    }),
  ];
};

// Vite 0.2.9's recursive PluginOption type exceeds TypeScript's comparison depth.
// oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the same function, typed shallower
const lazyPluginFactory = loadPlugins as unknown as Parameters<typeof lazyPlugins>[0];

// The VS Code extension loads the UI from its own files through webview URIs,
// so that build uses relative asset paths.
const bases: Record<string, string> = {
  preview: process.env.PREVIEW_BASE ?? "/enbu/web/",
  vscode: "./",
};
const outDirs: Record<string, string> = { preview: "dist-preview", vscode: "dist-vscode" };

export default defineConfig(({ mode }) => ({
  base: bases[mode],
  build: {
    outDir: outDirs[mode] ?? "dist",
  },
  fmt: {
    ignorePatterns: [
      "dist/**",
      "dist-preview/**",
      "dist-vscode/**",
      "index.html",
      "panda.config.ts",
      "postcss.config.cjs",
      "src/components/**",
      "src/routeTree.gen.ts",
      "src/bindings/**",
      "src/paraglide/**",
      "styled-system/**",
      "tsconfig*.json",
    ],
  },
  lint: {
    ignorePatterns: [
      "dist/**",
      "dist-preview/**",
      "dist-vscode/**",
      "src/routeTree.gen.ts",
      "src/bindings/**",
      "src/paraglide/**",
      "styled-system/**",
    ],
    options: {
      typeAware: true,
      typeCheck: true,
    },
    plugins: ["react", "typescript", "oxc", "jsx-a11y", "import"],
    rules: {
      "enbu/no-direct-wails-binding": "error",
      "enbu/no-error-alert-message": "error",
      "enbu/no-raw-error-display": "error",
      "enbu/no-px-font-size": "error",
      "enbu/prefer-native-element": "error",
      "jsx-a11y/alt-text": "error",
      "jsx-a11y/anchor-ambiguous-text": "error",
      "jsx-a11y/anchor-has-content": "error",
      "jsx-a11y/anchor-is-valid": "error",
      "jsx-a11y/aria-activedescendant-has-tabindex": "error",
      "jsx-a11y/aria-props": "error",
      "jsx-a11y/aria-proptypes": "error",
      "jsx-a11y/aria-role": "error",
      "jsx-a11y/aria-unsupported-elements": "error",
      "jsx-a11y/autocomplete-valid": "error",
      "jsx-a11y/click-events-have-key-events": "error",
      "jsx-a11y/control-has-associated-label": "error",
      "jsx-a11y/heading-has-content": "error",
      "jsx-a11y/html-has-lang": "error",
      "jsx-a11y/iframe-has-title": "error",
      "jsx-a11y/img-redundant-alt": "error",
      "jsx-a11y/interactive-supports-focus": "error",
      "jsx-a11y/label-has-associated-control": "error",
      "jsx-a11y/lang": "error",
      "jsx-a11y/media-has-caption": "error",
      "jsx-a11y/mouse-events-have-key-events": "error",
      "jsx-a11y/no-access-key": "error",
      "jsx-a11y/no-aria-hidden-on-focusable": "error",
      "jsx-a11y/no-autofocus": "error",
      "jsx-a11y/no-distracting-elements": "error",
      "jsx-a11y/no-interactive-element-to-noninteractive-role": "error",
      "jsx-a11y/no-noninteractive-element-interactions": "error",
      "jsx-a11y/no-noninteractive-element-to-interactive-role": "error",
      "jsx-a11y/no-noninteractive-tabindex": "error",
      "jsx-a11y/no-redundant-roles": "error",
      "jsx-a11y/no-static-element-interactions": "error",
      "jsx-a11y/prefer-tag-over-role": "off",
      "jsx-a11y/role-has-required-aria-props": "error",
      "jsx-a11y/role-supports-aria-props": "error",
      "jsx-a11y/scope": "error",
      "jsx-a11y/tabindex-no-positive": "error",
      "react/rules-of-hooks": "error",
      "react/exhaustive-deps": "error",
      "react/jsx-key": "error",
      "react/no-array-index-key": "error",
      "import/no-cycle": "error",
      "import/no-duplicates": "error",
      "import/no-self-import": "error",
      "react/only-export-components": "off",
      "typescript/no-floating-promises": "error",
      "vite-plus/prefer-vite-plus-imports": "error",
      // Code that runs strings or HTML.
      "no-eval": "error",
      "no-new-func": "error",
      "no-script-url": "error",
      "typescript/no-implied-eval": "error",
      "react/no-danger": "error",
      // No any, written or inferred: values from outside are checked into types.
      "typescript/no-explicit-any": "error",
      "typescript/no-unsafe-argument": "error",
      "typescript/no-unsafe-assignment": "error",
      "typescript/no-unsafe-call": "error",
      "typescript/no-unsafe-function-type": "error",
      "typescript/no-unsafe-member-access": "error",
      "typescript/no-unsafe-return": "error",
      "typescript/no-unsafe-type-assertion": "error",
      // Logs go through console.warn and console.error only.
      "no-console": ["error", { allow: ["warn", "error"] }],
      // UI text comes from web/messages through m.<key>(); only names and
      // symbols that no language translates stay literal.
      "react/jsx-no-literals": [
        "error",
        {
          allowedStrings: [
            "enbu",
            "💃",
            "GitHub",
            "settings.json",
            "Ctrl/Cmd + S",
            "+",
            "-",
            "~",
            "·",
          ],
        },
      ],
    },
    overrides: [
      {
        // Size limits for the app's code; tests get a longer file limit below.
        files: ["src/**/*.ts", "src/**/*.tsx"],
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
        // Pure modules: the logic of a feature, apart from its hooks (use-*.ts)
        // and views (*.tsx), reads no state, backend or host, so a unit test
        // calls it directly.
        files: ["src/features/**/*.ts", "src/components/**/*.ts"],
        rules: {
          "no-restricted-imports": [
            "error",
            {
              patterns: [
                {
                  group: [
                    "react",
                    "react-dom",
                    "@wailsio/*",
                    "**/lib/backend",
                    "**/lib/platform",
                    "**/lib/host",
                    "**/lib/session",
                  ],
                  message:
                    "A pure module must not reach React, the backend or the host; put IO in a use-*.ts hook.",
                },
              ],
            },
          ],
        },
      },
      {
        // Views render props and state from hooks: the backend is reached
        // only from use-*.ts hooks (and the session provider).
        files: ["src/**/*.tsx"],
        rules: {
          "no-restricted-imports": [
            "error",
            {
              patterns: [
                {
                  group: ["@wailsio/*", "**/lib/backend"],
                  message: "A view must not call the backend; put the call in a use-*.ts hook.",
                },
              ],
            },
          ],
        },
      },
      {
        files: [
          "src/**/use-*.ts",
          "src/**/*.test.ts",
          "src/**/*.test.tsx",
          "src/test/**",
          "src/lib/session.tsx",
        ],
        rules: { "no-restricted-imports": "off" },
      },
      {
        files: ["src/**/*.test.ts", "src/**/*.test.tsx", "src/test/**"],
        rules: {
          "max-lines": ["error", { max: 500, skipBlankLines: true, skipComments: true }],
          "max-lines-per-function": "off",
          complexity: "off",
          "react/jsx-no-literals": "off",
        },
      },
      {
        files: ["**/*.test.ts", "**/*.test.tsx", "src/test/**"],
        rules: {
          // Fixtures stand in for partial objects.
          "typescript/no-unsafe-type-assertion": "off",
          // expect(vi.mocked(backend).method) reads a mock, never calls it unbound.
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
          // Command-line scripts report on stdout.
          "no-console": "off",
        },
      },
      {
        files: [
          "src/lib/backend.ts",
          "src/lib/platform.ts",
          "src/lib/types.ts",
          "src/lib/vscode.ts",
          "src/lib/*.test.ts",
        ],
        rules: {
          "enbu/no-direct-wails-binding": "off",
        },
      },
    ],
    jsPlugins: [
      {
        name: "enbu",
        specifier: "./scripts/oxlint-plugin-enbu.mjs",
      },
      {
        name: "vite-plus",
        specifier: "vite-plus/oxlint-plugin",
      },
    ],
  },
  plugins: lazyPlugins(lazyPluginFactory),
  resolve: {
    alias: {
      "styled-system": resolve(__dirname, "styled-system"),
      "~/components": resolve(__dirname, "src/components"),
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["src/test/dom-polyfills.ts", "src/test/teardown.ts"],
    coverage: {
      provider: "v8",
      reportsDirectory: "../.tmp/coverage/frontend",
      reporter: ["text", "html", "lcov", "json-summary"],
      include: ["src/**/*.{ts,tsx}"],
      exclude: [
        "src/**/*.test.{ts,tsx}",
        "src/routeTree.gen.ts",
        "src/bindings/**",
        "src/paraglide/**",
        "src/test/**",
      ],
      reportOnFailure: true,
    },
  },
}));
