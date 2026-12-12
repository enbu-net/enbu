import { always } from "@antithesishq/bombadil";
import { extract } from "@antithesishq/bombadil/browser";

const selected = extract(({ document }) => {
  const choices = [...document.querySelectorAll('details input[type="radio"]:checked')];
  const modal = document.querySelector("details dialog[open]");
  return !modal || choices.some((choice) => choice.closest("details") === modal.closest("details"));
});
export const confirmsOnlySelectedVersions = always(() => selected.current);

const unique = extract(({ document }) => {
  const ids = [...document.querySelectorAll("[data-artifact]")].map((row) =>
    row.getAttribute("data-artifact"),
  );
  return new Set(ids).size === ids.length;
});
export const noDuplicateOutputs = always(() => unique.current);
