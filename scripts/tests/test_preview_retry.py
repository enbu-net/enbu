"""The Preview workflow must consume artifacts from the jobs that uploaded them."""

import os
import re
import subprocess
from pathlib import Path
from textwrap import dedent

import pytest

WORKFLOW = (
    Path(__file__).resolve().parents[2] / ".github/workflows/preview.yaml"
).read_text()


def job(name):
    body = WORKFLOW.split(f"\n  {name}:\n", 1)[1]
    return re.split(r"(?m)^  [\w-]+:$", body, maxsplit=1)[0]


def step(job_name, prefix):
    return next(
        block
        for block in re.split(r"(?m)^      - ", job(job_name))
        if block.startswith(prefix)
    )


def action_step(job_name, action):
    token = f"uses: {action}@"
    return next(
        block
        for block in re.split(r"(?m)^      - ", job(job_name))
        if block.startswith(token) or f"\n        {token}" in block
    )


def expression(block, key):
    return re.search(rf"(?m)^          {re.escape(key)}: (.+)$", block)[1]


def output(job_name, key):
    return re.search(rf"(?m)^      {re.escape(key)}: (.+)$", job(job_name))[1]


def render(value, context):
    match = re.fullmatch(r"\$\{\{ (.+) \}\}", value)
    assert match and match[1] in context, f"unknown workflow expression {value}"
    return context[match[1]]


def run(step_body, **env):
    script = step_body.split("\n        run: ", 1)[1]
    script = dedent(script.split("\n", 1)[1]) if script.startswith("|\n") else script
    return subprocess.run(
        ["bash", "-e", "-c", script],
        env={**os.environ, **env},
        capture_output=True,
        text=True,
        timeout=10,
        check=False,
    )


def upload(job_name, attempt, tmp_path, *, step_label, action, output_key):
    path = tmp_path / "output"
    path.write_text("")
    result = run(
        step(job_name, f"name: {step_label}\n"),
        GITHUB_OUTPUT=str(path),
        GITHUB_RUN_ATTEMPT=str(attempt),
    )
    assert result.returncode == 0, result.stderr
    key, name = path.read_text().strip().split("=", 1)
    context = {f"steps.archive.outputs.{key}": name}
    used_name = render(expression(action_step(job_name, action), "name"), context)
    exported_name = render(output(job_name, output_key), context)
    assert used_name == exported_name
    return used_name


def build(attempt, tmp_path):
    return upload(
        "build-web",
        attempt,
        tmp_path,
        step_label="Name the web artifact",
        action="actions/upload-artifact",
        output_key="preview_artifact",
    )


def prepare(attempt, tmp_path):
    return upload(
        "prepare-pages",
        attempt,
        tmp_path,
        step_label="Name the Pages artifact",
        action="actions/upload-pages-artifact",
        output_key="pages_artifact",
    )


def select(job_name, action, key, **context):
    return render(expression(action_step(job_name, action), key), context)


@pytest.mark.parametrize(
    ("overall", "build_attempt", "prepare_attempt"),
    [(1, 1, 1), (2, 1, 2), (3, 1, 1), (4, 4, 4)],
)
def test_preview_retries_select_each_successful_upload(
    tmp_path, overall, build_attempt, prepare_attempt
):
    # Successful jobs outside a partial retry retain their actual outputs.
    # Older archives remain visible; neither consumer may select by ambient
    # run_attempt, an unscoped default name, or the newest unrelated upload.
    web = build(build_attempt, tmp_path)
    pages = prepare(prepare_attempt, tmp_path)
    assert web == f"web-preview-{build_attempt}"
    assert pages == f"github-pages-{prepare_attempt}"
    archives = [build(attempt, tmp_path) for attempt in range(1, build_attempt)] + [
        prepare(attempt, tmp_path) for attempt in range(1, prepare_attempt)
    ]
    archives += [web, pages]
    assert len(set(archives)) == len(archives)

    assert "needs: [build-web]" in job("prepare-pages")
    assert "needs: [prepare-pages]" in job("deploy")
    assert "pages: write" not in job("prepare-pages")
    assert "id-token: write" not in job("prepare-pages")
    assert "pages: write" in job("deploy")

    download = select(
        "prepare-pages",
        "actions/download-artifact",
        "name",
        **{
            "needs.build-web.outputs.preview_artifact": web,
            "github.run_attempt": str(overall),
        },
    )
    deploy = select(
        "deploy",
        "actions/deploy-pages",
        "artifact_name",
        **{
            "needs.prepare-pages.outputs.pages_artifact": pages,
            "github.run_attempt": str(overall),
        },
    )
    assert [name for name in archives if name == download] == [web]
    assert [name for name in archives if name == deploy] == [pages]


@pytest.mark.parametrize(
    ("job_name", "label", "field", "source", "valid"),
    [
        (
            "prepare-pages",
            "Check web artifact handoff",
            "WEB_ARTIFACT",
            "needs.build-web.outputs.preview_artifact",
            "web-preview-1",
        ),
        (
            "deploy",
            "Check Pages artifact handoff",
            "PAGES_ARTIFACT",
            "needs.prepare-pages.outputs.pages_artifact",
            "github-pages-1",
        ),
    ],
)
def test_preview_handoffs_reject_missing_or_malformed_names(
    job_name, label, field, source, valid
):
    guard = step(job_name, f"name: {label}\n")
    assert expression(guard, field) == "${{ " + source + " }}"
    assert run(guard, **{field: valid}).returncode == 0
    for invalid in ("", "github-pages", "web-preview", "unexpected-1"):
        assert run(guard, **{field: invalid}).returncode != 0
