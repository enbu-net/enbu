"""Cross-reference the older reports with passed tests and completed screens."""

import json
import sys
from pathlib import Path

from review import CASES
from run_checks import LARGE

ROOT = Path(".tmp/next")
REGISTRY = Path(__file__).with_name("history.txt")
# Named saves are the non-Windows fallback. The anonymous file test
# exercises the Linux implementation and Windows' delete-on-close branch.
UNAVAILABLE = set()
if sys.platform == "win32":
    UNAVAILABLE.update(
        {
            "NamedSaveFallback",
            "SaveDoesNotRemoveSubstitutedFile",
            "SpoolIsEncryptedAndTruncationBlocksPublication",
            "InterruptedFallbackLeavesNoPlaintext",
        }
    )
elif not sys.platform.startswith("linux"):
    UNAVAILABLE.add("InterruptedSaveLeavesNoPlaintext")


def entries():
    for line in REGISTRY.read_text(encoding="utf-8").splitlines():
        if line.startswith("# "):
            title = line[2:]
            continue
        number, label, checks, screens = line.split("|")
        yield title, number, label, checks.split(), screens.split()


def main(full):
    report = ROOT / "history.md"
    report.write_text("# 照合中\n", encoding="utf-8")
    cases = {suffix: f"{p}.Test{suffix}" for p, _, suffix in CASES}
    regression = (ROOT / "review.md").read_text(encoding="utf-8")
    screens = set(json.loads((ROOT / "screens.json").read_text()))
    lines = [
        "# 過去の指摘と回帰検査",
        "",
        "この表は今回通過したテストと画面に照合したものです。各検査の条件は [一覧](review.md) で確認できます。",
        "同じ検査が複数の指摘に関係します。対象外はこの OS で実行できない検査です。",
        "",
    ]
    last = None
    count = 0
    for title, number, label, checks, shots in entries():
        if title != last:
            lines.extend(
                [
                    f"## {title}",
                    "",
                    "| 項目 | 確認条件 | Go テスト | 画面 |",
                    "|---|---|---|---|",
                ]
            )
            last = title
        passed = []
        for test in checks:
            if test in UNAVAILABLE:
                passed.append(f"Test{test}（対象外）")
                continue
            if test not in cases or f"{cases[test]}` | 通過 |" not in regression:
                raise SystemExit("Missing evidence for " + test)
            passed.append(f"`Test{test}`")
        if not screens.issuperset(shots):
            raise SystemExit("Missing UI evidence for " + label)
        count += 1
        lines.append(
            f"| {number} | {label} | {', '.join(passed)} | {', '.join(shots) or '—'} |"
        )
    if full:
        lines.extend(["", "## 長期・大容量試験", ""])
        for suite, checks in LARGE.items():
            if json.loads((ROOT / (suite + ".json")).read_text()) != checks:
                raise SystemExit("Incomplete scale suite " + suite)
            lines.append(f"- {suite}　" + ", ".join(f"`Test{x}`" for x in checks))
    report.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"PASS {count} historical checks, {len(screens)} screens. See {report}.")


if __name__ == "__main__":
    main("--full" in sys.argv)
