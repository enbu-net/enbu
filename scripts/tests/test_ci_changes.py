import pytest

import ci_changes


@pytest.mark.parametrize(
    "paths",
    [
        ["README.md"],
        ["README.ja.md", "AGENTS.md", "ROADMAP.md"],
        ["docs/storage.md", "docs/images/flow.svg"],
        ["LICENSE", ".coderabbit.yaml", ".github/pull_request_template.md"],
    ],
)
def test_docs_only_changes_skip_code_jobs(paths):
    assert not any(ci_changes.select(paths).values())


@pytest.mark.parametrize(
    "path",
    [
        # A test reads it, so it is not documentation for CI.
        "test/simulation/README.md",
        "vscode/README.md",
        "web/AGENTS.md",
        "app/app.go",
        "web/src/main.tsx",
        "renovate.json",
    ],
)
def test_any_other_path_runs_code_jobs(path):
    assert ci_changes.select(["README.md", path])["code"]


def test_pull_requests_select_from_their_diff(monkeypatch, tmp_path):
    output = tmp_path / "out"
    monkeypatch.setattr(
        ci_changes.subprocess,
        "check_output",
        lambda *a, **k: b"README.md\0docs/storage.md\0",
    )
    monkeypatch.setenv("GITHUB_EVENT_NAME", "pull_request")
    monkeypatch.setenv("GITHUB_OUTPUT", str(output))
    monkeypatch.delenv("GITHUB_STEP_SUMMARY", raising=False)
    ci_changes.main()
    assert output.read_text().split() == [
        "code=false",
        "desktop=false",
        "windows_gui=false",
        "identity=false",
        "macos=false",
        "web=false",
        "renovate=false",
    ]


@pytest.mark.parametrize("event", ["schedule", "workflow_dispatch"])
def test_main_runs_everything(monkeypatch, tmp_path, event):
    output = tmp_path / "out"
    monkeypatch.setenv("GITHUB_EVENT_NAME", event)
    monkeypatch.setenv("GITHUB_OUTPUT", str(output))
    monkeypatch.delenv("GITHUB_STEP_SUMMARY", raising=False)
    ci_changes.main()
    assert output.read_text().split() == [
        "code=true",
        "desktop=true",
        "windows_gui=true",
        "identity=true",
        "macos=true",
        "web=true",
        "renovate=true",
    ]


def test_unreadable_diff_runs_everything(monkeypatch, tmp_path):
    def fail(*args, **kwargs):
        raise ci_changes.subprocess.CalledProcessError(128, args[0])

    output = tmp_path / "out"
    monkeypatch.setattr(ci_changes.subprocess, "check_output", fail)
    monkeypatch.setenv("GITHUB_EVENT_NAME", "pull_request")
    monkeypatch.setenv("GITHUB_OUTPUT", str(output))
    monkeypatch.delenv("GITHUB_STEP_SUMMARY", raising=False)
    ci_changes.main()
    assert output.read_text().split() == [
        "code=true",
        "desktop=true",
        "windows_gui=true",
        "identity=true",
        "macos=true",
        "web=true",
        "renovate=true",
    ]


@pytest.mark.parametrize(
    "path,areas",
    [
        ("app/app.go", set()),
        ("pkg/artifact/repository/control.go", set()),
        ("cli/push.go", set()),
        ("desktop/wails/main.go", {"desktop", "windows_gui", "macos"}),
        ("desktop/service.go", {"desktop", "windows_gui", "macos"}),
        ("packaging/darwin/Info.plist", {"desktop", "windows_gui", "macos"}),
        ("web/src/main.tsx", {"desktop", "windows_gui", "macos", "web"}),
        ("pkg/identity/tpm.go", {"identity", "macos"}),
        ("pkg/storage/oci/oci.go", {"identity", "macos"}),
        ("test/identitye2e/e2e_test.go", {"identity", "macos"}),
        ("test/nativegui/loopbackoci/main.go", {"windows_gui"}),
        ("test/nativegui/loopbackoci/main_test.go", {"windows_gui"}),
        ("test/nativeguide/home.go", set()),
        ("tools/reproarchive/main.go", set()),
        ("pkg/wininstall/install.go", {"windows_gui"}),
        ("pkg/wininstall/system_windows.go", {"windows_gui"}),
        ("desktop/smoke/stage-macos.sh", {"desktop", "windows_gui", "macos"}),
        ("tools/release-darwin/dmg-settings.py", set()),
        ("renovate.json", {"renovate"}),
        ("app/watch_darwin.go", {"macos"}),
        ("pkg/artifact/repository/lock_unix_test.go", {"macos"}),
        ("app/darwinish.go", set()),
    ],
)
def test_slow_area_jobs_follow_the_paths_they_check(path, areas):
    plan = ci_changes.select([path])
    assert plan["code"]
    assert {area for area in ci_changes.AREAS if plan[area]} == areas


@pytest.mark.parametrize(
    "path",
    [
        "go.mod",
        "go.sum",
        "Taskfile.yaml",
        "aqua.yaml",
        ".github/workflows/ci.yaml",
        ".github/actions/setup-go/action.yaml",
    ],
)
def test_shared_inputs_run_every_area(path):
    assert all(ci_changes.select([path]).values())
