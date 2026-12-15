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
    desktopContentSecurityPolicy,
  ];
};

// The desktop app's page may run only its own scripts and reach only its own
// origin (the Wails bindings), so text a teammate wrote cannot load code even
// if it ever reached the DOM unescaped. The VS Code extension sets its own
// policy (vscode/src/webview.ts), and the dev server needs inline scripts.
const desktopPolicy = [
  "default-src 'none'",
  "base-uri 'self'",
  "form-action 'none'",
  "img-src 'self' data: https://avatars.githubusercontent.com",
  "font-src 'self' data:",
  // Panda and Ark UI set inline styles.
  "style-src 'self' 'unsafe-inline'",
  "script-src 'self'",
  "connect-src 'self'",
].join("; ");

const desktopContentSecurityPolicy = {
  name: "enbu-desktop-csp",
  apply: (_config: unknown, env: { command: string; mode: string }) =>
    env.command === "build" && env.mode === "production",
  // A tag, not a string replace, so reformatting index.html cannot drop it.
  transformIndexHtml: () => [
    {
      tag: "meta",
      attrs: { "http-equiv": "Content-Security-Policy", content: desktopPolicy },
      injectTo: "head-prepend" as const,
    },
  ],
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
  base: bases[mode] ?? "/",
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
    plugins: ["react", "typescript", "oxc", "jsx-a11y", "import", "unicorn", "promise", "vitest"],
    categories: { correctness: "error", suspicious: "error", perf: "error" },
    rules: {
      // The automatic JSX runtime needs no React in scope.
      "react/react-in-jsx-scope": "off",
      // TypeScript's noImplicitReturns and switch-exhaustiveness-check cover
      // returns; this rule flags exhaustive switches and effect cleanups.
      "typescript/consistent-return": "off",
      // vi.fn() takes its type from vi.mocked() and the module it stands in for.
      "vitest/require-mock-type-parameters": "off",
      // fast-check is used through its namespace (fc.property, fc.array).
      "import/no-named-as-default-member": "off",
      // The VS Code webview API's postMessage takes no target origin, and
      // nothing here calls window.postMessage.
      "unicorn/require-post-message-target-origin": "off",
      // Vitest takes a message as expect's second argument.
      "vitest/valid-expect": ["error", { maxArgs: 2 }],
      // Stylesheets load for their side effect.
      "import/no-unassigned-import": ["error", { allow: ["**/*.css"] }],
      // An async event handler is fine; React ignores what it returns.
      "typescript/no-misused-promises": ["error", { checksVoidReturn: { attributes: false } }],
      "typescript/await-thenable": "error",
      "typescript/switch-exhaustiveness-check": "error",
      "typescript/no-non-null-assertion": "error",
      "typescript/restrict-template-expressions": "error",
      "typescript/no-base-to-string": "error",
      "typescript/only-throw-error": "error",
      "typescript/prefer-promise-reject-errors": "error",
      "typescript/no-unnecessary-type-assertion": "error",
      "typescript/no-unnecessary-condition": "error",
      // || stays for strings and booleans, where an empty value falls back on purpose.
      "typescript/prefer-nullish-coalescing": [
        "error",
        { ignorePrimitives: { string: true, boolean: true } },
      ],
      "typescript/consistent-type-imports": ["error", { disallowTypeAnnotations: false }],
      // An empty string and a missing value read alike as "nothing"; other values say so explicitly.
      "typescript/strict-boolean-expressions": [
        "error",
        { allowNullableString: true, allowNullableBoolean: true },
      ],
      "typescript/prefer-readonly": "error",
      "typescript/no-unnecessary-boolean-literal-compare": "error",
      "typescript/no-unnecessary-template-expression": "error",
      "typescript/prefer-optional-chain": "error",
      "typescript/return-await": "error",
      "typescript/no-deprecated": "error",
      eqeqeq: "error",
      "no-param-reassign": "error",
      "prefer-const": "error",
      "no-var": "error",
      "typescript/no-unnecessary-type-arguments": "error",
      "typescript/no-redundant-type-constituents": "error",
      "typescript/no-duplicate-type-constituents": "error",
      "typescript/no-meaningless-void-operator": "error",
      "typescript/no-mixed-enums": "error",
      "typescript/unbound-method": "error",
      "typescript/no-array-delete": "error",
      "typescript/no-for-in-array": "error",
      "typescript/prefer-reduce-type-parameter": "error",
      "typescript/prefer-return-this-type": "error",
      "typescript/related-getter-setter-pairs": "error",
      "typescript/use-unknown-in-catch-callback-variable": "error",
      "typescript/no-useless-default-assignment": "error",
      "react/no-unstable-nested-components": "error",
      "react/jsx-no-useless-fragment": ["error", { allowExpressions: true }],
      "react/no-children-prop": "error",
      "react/self-closing-comp": "error",
      "react/jsx-no-constructed-context-values": "error",
      "enbu/no-direct-backend-adapter": "error",
      // Effects only inside the narrow hooks allowed below (see the rule's message).
      "enbu/no-effect": "error",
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
        // Views render props and state from hooks: the backend and the host
        // are reached only from use-*.ts hooks (and the session provider).
        files: ["src/**/*.tsx"],
        rules: {
          "no-restricted-imports": [
            "error",
            {
              patterns: [
                {
                  group: ["@wailsio/*", "**/lib/backend", "**/lib/platform", "**/lib/host"],
                  message:
                    "A view must not call the backend or the host; put the call in a use-*.ts hook.",
                },
              ],
            },
          ],
        },
      },
      {
        // Hooks live in use-*.ts files, apart from views and pure modules.
        files: ["src/**/*.ts", "src/**/*.tsx"],
        rules: { "enbu/hook-in-hook-file": "error" },
      },
      {
        files: [
          "src/**/use-*.ts",
          "src/**/use-*.tsx",
          "src/**/*.test.ts",
          "src/**/*.test.tsx",
          "src/test/**",
          "src/lib/session.tsx",
          "src/main.tsx",
        ],
        rules: { "no-restricted-imports": "off", "enbu/hook-in-hook-file": "off" },
      },
      {
        // The only Effects: reading the backend when a key changes, and
        // listening to the window.
        files: ["src/lib/use-query.ts", "src/lib/use-window-event.ts"],
        rules: { "enbu/no-effect": "off" },
      },
      {
        files: ["src/**/*.test.ts", "src/**/*.test.tsx", "src/test/**"],
        rules: {
          "max-lines": ["error", { max: 500, skipBlankLines: true, skipComments: true }],
          "max-lines-per-function": "off",
          complexity: "off",
          "react/jsx-no-literals": "off",
          "react/jsx-no-constructed-context-values": "off",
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
        // Park UI's generated components keep their upstream code.
        files: ["src/components/ui/**"],
        rules: { "typescript/strict-boolean-expressions": "off" },
      },
      {
        // Tests, scripts and the Bombadil spec drive one screen or one
        // process step by step: each await waits for the one before it.
        files: ["**/*.test.ts", "**/*.test.tsx", "src/test/**", "scripts/**", "bombadil/**"],
        rules: {
          "no-await-in-loop": "off",
          // A helper beside the test that uses it reads better than one at
          // the top, and a test's speed does not hang on it.
          "unicorn/consistent-function-scoping": "off",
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
          // Command-line scripts report on stdout.
          "no-console": "off",
        },
      },
      {
        files: [
          "src/lib/backend.ts",
          "src/lib/platform.ts",
          "src/lib/types.ts",
          "src/lib/*.test.ts",
        ],
        rules: {
          "enbu/no-direct-backend-adapter": "off",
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
