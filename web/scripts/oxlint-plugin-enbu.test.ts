import { describe, expect, it, vi } from "vite-plus/test";
import { rules } from "./oxlint-plugin-enbu.mjs";

type RuleName = keyof typeof rules;

function visitorsFor(name: RuleName) {
  const report = vi.fn();
  const caughtVariable = {};
  const scope = { set: new Map([["err", caughtVariable]]), upper: null };
  const context = {
    report,
    sourceCode: {
      getDeclaredVariables: () => [caughtVariable],
      getScope: () => scope,
    },
  };
  return {
    report,
    visitors: rules[name].create(context) as Record<string, (node: unknown) => void>,
  };
}

describe("enbu Oxlint rules", () => {
  it("rejects direct display of caught error details", () => {
    const { report, visitors } = visitorsFor("no-raw-error-display");
    visitors.CatchClause({});
    visitors.MemberExpression({
      type: "MemberExpression",
      computed: false,
      object: { type: "Identifier", name: "err" },
      property: { type: "Identifier", name: "message" },
    });
    visitors.CallExpression({
      type: "CallExpression",
      callee: { type: "Identifier", name: "String" },
      arguments: [{ type: "Identifier", name: "err" }],
    });
    visitors.TemplateLiteral({
      type: "TemplateLiteral",
      expressions: [{ type: "Identifier", name: "err" }],
    });

    expect(report).toHaveBeenCalledTimes(3);
  });

  it("rejects Wails access outside the backend adapter", () => {
    const { report, visitors } = visitorsFor("no-direct-backend-adapter");
    const literal = (value: string) => ({ type: "Literal", value });
    visitors.ImportDeclaration({
      source: literal("../bindings/github.com/enbu-net/enbu/desktop/wails"),
    });
    visitors.ImportDeclaration({ source: literal("@wailsio/runtime") });
    visitors.ImportExpression({ source: literal("../../bindings/events") });
    visitors.ExportNamedDeclaration({ source: literal("./bindings/x/models") });
    visitors.ImportDeclaration({ source: literal("../lib/backend") });
    visitors.ImportDeclaration({ source: literal("./binding-helpers") });
    visitors.ExportNamedDeclaration({ source: null });

    expect(report).toHaveBeenCalledTimes(4);
  });

  it("keeps hooks on the shared backend across the editor and preview", () => {
    const { report, visitors } = visitorsFor("no-direct-backend-adapter");
    const source = (value: string) => ({ source: { type: "Literal", value } });
    visitors.ImportDeclaration(source("../../lib/vscode"));
    visitors.ImportExpression(source("../../lib/mock-backend"));
    visitors.ExportNamedDeclaration(source("../lib/vscode.ts"));
    visitors.ExportAllDeclaration(source("../lib/mock-state"));
    expect(report).toHaveBeenCalledTimes(4);

    visitors.ImportDeclaration(source("../../lib/backend"));
    visitors.ImportDeclaration(source("../../lib/use-host"));
    visitors.ImportDeclaration(source("../../lib/webview-protocol"));
    expect(report).toHaveBeenCalledTimes(4);
  });

  it("rejects string-based ErrorAlert props", () => {
    const { report, visitors } = visitorsFor("no-error-alert-message");
    visitors.JSXOpeningElement({
      name: { type: "JSXIdentifier", name: "ErrorAlert" },
      attributes: [
        {
          type: "JSXAttribute",
          name: { type: "JSXIdentifier", name: "message" },
        },
      ],
    });

    expect(report).toHaveBeenCalledOnce();
  });

  it("rejects generic raw Error message fallbacks", () => {
    const { report, visitors } = visitorsFor("no-raw-error-display");
    visitors.ConditionalExpression({
      type: "ConditionalExpression",
      test: {
        type: "BinaryExpression",
        operator: "instanceof",
        left: { type: "Identifier", name: "failure" },
        right: { type: "Identifier", name: "Error" },
      },
      consequent: {
        type: "MemberExpression",
        computed: false,
        object: { type: "Identifier", name: "failure" },
        property: { type: "Identifier", name: "message" },
      },
      alternate: {
        type: "CallExpression",
        callee: { type: "Identifier", name: "String" },
        arguments: [{ type: "Identifier", name: "failure" }],
      },
    });

    expect(report).toHaveBeenCalledOnce();
  });

  it("prefers native elements to widget roles and aria-modal", () => {
    const { report, visitors } = visitorsFor("prefer-native-element");
    const attribute = (name: string, value?: unknown) => ({
      type: "JSXAttribute",
      name: { type: "JSXIdentifier", name },
      value,
    });
    const literal = (value: string) => ({ type: "Literal", value });
    visitors.JSXOpeningElement({ attributes: [attribute("role", literal("button"))] });
    visitors.JSXOpeningElement({
      attributes: [
        attribute("role", { type: "JSXExpressionContainer", expression: literal("dialog") }),
        attribute("aria-modal", literal("true")),
      ],
    });
    visitors.JSXOpeningElement({ attributes: [attribute("role", literal("status"))] });
    visitors.JSXOpeningElement({ attributes: [attribute("role", literal("tab"))] });

    expect(report).toHaveBeenCalledTimes(3);
  });

  it("rejects px font sizes in JSX props and style objects", () => {
    const { report, visitors } = visitorsFor("no-px-font-size");
    const attribute = (value: string) => ({
      type: "JSXAttribute",
      name: { type: "JSXIdentifier", name: "fontSize" },
      value: { type: "Literal", value },
    });
    visitors.JSXOpeningElement({ attributes: [attribute("14px")] });
    visitors.JSXOpeningElement({ attributes: [attribute("sm")] });
    visitors.Property({
      key: { type: "Identifier", name: "fontSize" },
      value: { value: "12.5px" },
    });
    visitors.Property({ key: { type: "Literal", value: "font-size" }, value: { value: "1rem" } });

    expect(report).toHaveBeenCalledTimes(2);
  });

  it("rejects hooks declared outside use-* files", () => {
    const { report, visitors } = visitorsFor("hook-in-hook-file");
    visitors.FunctionDeclaration({ id: { type: "Identifier", name: "useCopy" } });
    visitors.FunctionDeclaration({ id: { type: "Identifier", name: "user" } });
    visitors.VariableDeclarator({
      id: { type: "Identifier", name: "useWidth" },
      init: { type: "ArrowFunctionExpression" },
    });
    visitors.VariableDeclarator({
      id: { type: "Identifier", name: "useWidth" },
      init: { type: "CallExpression" },
    });

    expect(report).toHaveBeenCalledTimes(2);
  });

  it("rejects React's Effects, by import or through the namespace", () => {
    const { report, visitors } = visitorsFor("no-effect");
    const from = (source: string) => ({ source: { value: source } });
    for (const name of ["useEffect", "useLayoutEffect", "useInsertionEffect"]) {
      visitors.ImportSpecifier({ imported: { name }, parent: from("react") });
    }
    visitors.ImportSpecifier({ imported: { name: "useState" }, parent: from("react") });
    visitors.ImportSpecifier({ imported: { name: "useEffect" }, parent: from("./effects") });
    visitors.ImportNamespaceSpecifier({ local: { name: "React" }, parent: from("react") });
    visitors.ImportDefaultSpecifier({ local: { name: "R" }, parent: from("react") });
    const member = (object: string, property: string) => ({
      computed: false,
      object: { type: "Identifier", name: object },
      property: { type: "Identifier", name: property },
    });
    visitors.MemberExpression(member("React", "useEffect"));
    visitors.MemberExpression(member("R", "useLayoutEffect"));
    visitors.MemberExpression(member("React", "useMemo"));
    visitors.MemberExpression(member("other", "useEffect"));
    // React["useEffect"], and React[useEffect] which names whatever the variable holds.
    visitors.MemberExpression({
      computed: true,
      object: { type: "Identifier", name: "React" },
      property: { type: "Literal", value: "useEffect" },
    });
    visitors.MemberExpression({
      computed: true,
      object: { type: "Identifier", name: "React" },
      property: { type: "Identifier", name: "useEffect" },
    });
    const key = (name: string, computed = false) => ({
      computed,
      key: { type: "Identifier", name },
    });
    visitors.VariableDeclarator({
      id: {
        type: "ObjectPattern",
        properties: [
          key("useEffect"),
          key("useState"),
          key("useEffect", true),
          { computed: false, key: { type: "Literal", value: "useLayoutEffect" } },
        ],
      },
      init: { name: "React" },
    });

    expect(report).toHaveBeenCalledTimes(8);
  });
});
