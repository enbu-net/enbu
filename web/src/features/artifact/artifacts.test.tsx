import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError, displayError, formatDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";
import {
  container,
  labelledInput,
  queryButton,
  renderAndSettle,
  setupDom,
  settle,
  typeInto,
} from "../../test/dom";
import { defined } from "../../test/must";
import { Artifacts } from "./artifacts";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();
it("saves only the selected path and refreshes the same repository", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [{ id: "a", path: "cert.pem", candidates: [], versions: 1, state: "remote" }],
    pending: 0,
    outbox: 0,
    recovery: [],
  });
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  await act(async () => {
    defined(queryButton(m.artifact_pull())).click();
    await settle();
  });
  expect(backend.PullArtifact).toHaveBeenCalledWith("/repo", "shown", "a", "cert.pem");
  expect(backend.GetArtifacts).toHaveBeenLastCalledWith("/repo", "shown");
  expect(backend.PushArtifacts).not.toHaveBeenCalled();
});

function fork(...ids: string[]) {
  return {
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
    branches: ids.map((head) => ({
      head,
      policy: head,
      members: ["common", head],
      grants: [],
      bindings: [{ device: head, role: "admin" }],
    })),
  };
}

async function click(button: HTMLElement | null) {
  await act(async () => {
    defined(button).click();
    await settle();
  });
}

it("requires every branch review and an explicit choice before resolution", async () => {
  const overview = vi.mocked(backend.GetArtifacts);
  overview
    .mockResolvedValueOnce(fork("first", "second"))
    .mockResolvedValue({ files: [], pending: 0, outbox: 0, recovery: [] });
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  const confirm = defined(queryButton(m.artifact_confirmBranch()));
  expect(queryButton(m.artifact_push())).toBeNull();
  expect(container.textContent).toContain("admin");
  expect(container.textContent).toContain(m.artifact_differs());
  expect(confirm.disabled).toBe(true);
  await click(labelledInput(m.artifact_reviewed({ number: 1 })));
  await click(labelledInput(m.artifact_reviewed({ number: 2 })));
  expect(confirm.disabled).toBe(true);
  await click(labelledInput(m.artifact_choose({ number: 2 })));
  expect(confirm.disabled).toBe(false);
  await click(confirm);
  expect(backend.ResolveArtifactControl).toHaveBeenCalledWith("/repo", "shown", "second", [
    "first",
    "second",
  ]);
  expect(queryButton(m.artifact_confirmBranch())).toBeNull();
  expect(queryButton(m.artifact_push())).not.toBeNull();
});

it("discards a review when a third head appears during refresh", async () => {
  vi.mocked(backend.GetArtifacts)
    .mockResolvedValueOnce(fork("a", "b"))
    .mockResolvedValue(fork("a", "b", "c"));
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  await click(labelledInput(m.artifact_reviewed({ number: 1 })));
  await click(labelledInput(m.artifact_choose({ number: 1 })));
  await click(queryButton(m.artifact_refresh()));
  expect(defined(labelledInput(m.artifact_reviewed({ number: 1 }))).checked).toBe(false);
  expect(defined(labelledInput(m.artifact_choose({ number: 1 }))).checked).toBe(false);
  expect(defined(queryButton(m.artifact_confirmBranch())).disabled).toBe(true);
});

it("saves a colliding name under a path assigned to exactly one ID", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: ["a", "b"].map((id) => ({
      id,
      path: "cert.pem",
      candidates: [],
      versions: 1,
      state: "remote",
    })),
    pending: 0,
    outbox: 0,
    recovery: [],
  });
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  const path = defined(
    container.querySelector<HTMLInputElement>(
      `input[aria-label="${m.artifact_destination({ id: "b" })}"]`,
    ),
  );
  typeInto(path, "second.pem");
  await click(queryButton(m.artifact_pull(), defined(path.closest("form"))));
  expect(backend.PullArtifact).toHaveBeenCalledWith("/repo", "shown", "b", "second.pem");
});

it.each([
  { state: "added", base: [], action: m.artifact_untrack, help: m.artifact_untrackHelp },
  {
    state: "changed",
    base: ["installed"],
    action: m.artifact_stopSharing,
    help: m.artifact_stopHelp,
  },
])(
  "confirms removal of the exact $state mapping and preserves local changes",
  async ({ state, base, action, help }) => {
    const panel = { files: [], pending: 0, outbox: 0, recovery: [] };
    vi.mocked(backend.GetArtifacts)
      .mockResolvedValueOnce({
        ...panel,
        files: [
          {
            id: "tracked",
            path: "config.json",
            candidates: [],
            versions: base.length,
            state,
            base,
          },
        ],
      })
      .mockResolvedValue(panel);
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    await click(queryButton(action()));
    const dialog = defined(container.querySelector("dialog"));
    expect(dialog.textContent).toContain("config.json");
    expect(dialog.textContent).toContain(help());
    await click(queryButton(m.artifact_cancel(), dialog));
    expect(backend.RemoveArtifact).not.toHaveBeenCalled();
    await click(queryButton(action()));
    await click(queryButton(action(), defined(container.querySelector("dialog"))));
    expect(backend.RemoveArtifact).toHaveBeenCalledWith(
      "/repo",
      "shown",
      "tracked",
      "config.json",
      base,
    );
    expect(queryButton(action())).toBeNull();
    expect(backend.PushArtifacts).not.toHaveBeenCalled();
  },
);

it("does not offer removal for a remote file or interrupt a queued publication", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [
      { id: "local", path: "config.json", state: "added", candidates: [], versions: 0 },
      { id: "someone", path: "team.json", state: "remote", candidates: [], versions: 1 },
    ],
    pending: 0,
    outbox: 1,
    recovery: [],
  });
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  expect(defined(queryButton(m.artifact_untrack())).disabled).toBe(true);
  expect(queryButton(m.artifact_stopSharing())).toBeNull();
});

it.each([
  ["unavailable", m.error_unavailable],
  ["internal", m.error_internal],
  ["access_denied", m.error_access_denied],
  ["untrusted_state", m.error_untrusted_state],
] as const)(
  "does not mistake a workspace read failure (%s) for an invitation",
  async (code, message) => {
    vi.mocked(backend.GetArtifacts)
      .mockRejectedValueOnce(createAppError(code))
      .mockResolvedValue({ files: [], pending: 0, outbox: 0, recovery: [] });
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    expect(queryButton(m.artifact_request())).toBeNull();
    expect(container.textContent).toContain(message());
    await click(queryButton(m.artifact_refresh()));
    expect(container.textContent).toContain(m.artifact_membership());
    expect(backend.EnrollArtifact).not.toHaveBeenCalled();
  },
);

it("reports a GitHub package denial without diagnosing its cause or asking readers for write access", async () => {
  const params = { owner: "team", package: "files" };
  vi.mocked(backend.GetArtifacts)
    .mockRejectedValueOnce(createAppError("ghcr_access_denied", params))
    .mockResolvedValue({ files: [], pending: 0, outbox: 0, recovery: [] });

  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  expect(container.textContent).toContain("team/files");
  expect(container.textContent).toContain("Read to download, Write to upload");
  expect(container.textContent).toContain("If it belongs to an organization");
  expect(container.textContent).toContain("Device approval in enbu is separate.");
  expect(queryButton(m.artifact_request())).toBeNull();
  expect(backend.EnrollArtifact).not.toHaveBeenCalled();

  const japanese = formatDisplayError(displayError("ghcr_access_denied", params), "ja");
  expect(japanese).toContain("team/files");
  expect(japanese).toContain("ダウンロードには読み取り、アップロードには書き込み");
  expect(japanese).toContain("組織のパッケージで、すでに権限がある場合は");
  expect(japanese).toContain("enbu の端末承認とは別です。");

  await click(queryButton(m.artifact_refresh()));
  expect(container.textContent).toContain(m.artifact_membership());
});

it("lets a new device copy the request while the repository cannot open, then refresh after approval", async () => {
  vi.mocked(backend.GetArtifacts)
    .mockRejectedValueOnce(createAppError("enrollment_required"))
    .mockRejectedValueOnce(createAppError("unavailable"))
    .mockResolvedValueOnce({ files: [], pending: 0, outbox: 0, recovery: [] })
    .mockRejectedValue(createAppError("unavailable"));
  const enrollment = {
    device: "trusted-device",
    request: JSON.stringify({ device: "trusted-device", request: "encoded" }),
    review: { comparison_code: "012345", expires_at: "2027-01-01T03:00:00Z" },
  };
  vi.mocked(backend.EnrollArtifact).mockResolvedValue(enrollment);
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  await click(queryButton(m.artifact_request()));
  expect(backend.EnrollArtifact).toHaveBeenCalledWith("/repo", "shown");
  expect(container.textContent).toContain(enrollment.device);
  expect(container.textContent).toContain(enrollment.review.expires_at);
  expect(queryButton(m.artifact_reissueEnrollment())).not.toBeNull();
  const document = defined(container.querySelector<HTMLTextAreaElement>("#artifact-document"));
  expect(document.value).toBe(enrollment.request);
  expect(document.readOnly).toBe(true);
  await click(queryButton(m.artifact_refresh()));
  expect(defined(container.querySelector<HTMLTextAreaElement>("#artifact-document")).value).toBe(
    enrollment.request,
  );
  expect(container.textContent).toContain(m.error_unavailable());
  expect(queryButton(m.artifact_request())).toBeNull();
  expect(queryButton(m.artifact_reissueEnrollment())).toBeNull();
  await click(queryButton(m.artifact_refresh()));
  expect(container.querySelector("#artifact-document")).toBeNull();
  expect(container.textContent).toContain(m.artifact_membership());
  await click(queryButton(m.artifact_refresh()));
  expect(container.querySelector("#artifact-document")).toBeNull();
  expect(backend.EnrollArtifact).toHaveBeenCalledOnce();
});

it.each(["access_denied", "keyring_locked"] as const)(
  "keeps a created join request visible when the next read fails with %s",
  async (code) => {
    vi.mocked(backend.GetArtifacts)
      .mockRejectedValueOnce(createAppError("enrollment_required"))
      .mockRejectedValue(createAppError(code));
    const enrollment = {
      device: "trusted-device",
      request: "signed request",
      review: { comparison_code: "012345", expires_at: "2027-01-01T03:00:00Z" },
    };
    vi.mocked(backend.EnrollArtifact).mockResolvedValue(enrollment);
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    await click(queryButton(m.artifact_request()));
    await click(queryButton(m.artifact_refresh()));
    expect(defined(container.querySelector<HTMLTextAreaElement>("#artifact-document")).value).toBe(
      enrollment.request,
    );
    expect(container.textContent).toContain(enrollment.review.expires_at);
    expect(queryButton(m.artifact_request())).toBeNull();
    expect(queryButton(m.artifact_reissueEnrollment())).toBeNull();
    expect(backend.EnrollArtifact).toHaveBeenCalledOnce();
  },
);

it("requires independent device confirmation and keeps the request on failed approval", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
  });
  vi.mocked(backend.AdmitArtifact).mockRejectedValueOnce(createAppError("invalid_argument"));
  vi.mocked(backend.InspectArtifactEnrollment).mockResolvedValueOnce({
    comparison_code: "012345",
    expires_at: "2027-01-01T03:00:00Z",
  });
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  await click(container.querySelector("summary"));
  const request = defined(container.querySelector<HTMLTextAreaElement>("#artifact-request"));
  const json = JSON.stringify({ device: "claimed", request: "encoded" });
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(
      request,
      json,
    );
    request.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const confirm = defined(queryButton(m.artifact_approve()));
  expect(confirm.disabled).toBe(true);
  const input = defined(container.querySelector<HTMLInputElement>("#artifact-device"));
  expect(input.value).toBe("");
  await click(queryButton(m.artifact_inspectEnrollment()));
  expect(backend.InspectArtifactEnrollment).toHaveBeenCalledExactlyOnceWith("/repo", "shown", json);
  expect(container.textContent).toContain("2027-01-01T03:00:00Z");
  expect(input.value).toBe("");
  expect(confirm.disabled).toBe(true);
  typeInto(input, "other");
  await click(confirm);
  expect(backend.AdmitArtifact).toHaveBeenCalledWith("/repo", "shown", json, "other");
  expect(request.value).toBe(json);
  expect(container.textContent).not.toContain(m.artifact_approved({ device: "other" }));
  typeInto(input, " claimed ");
  await click(confirm);
  expect(backend.AdmitArtifact).toHaveBeenLastCalledWith("/repo", "shown", json, "claimed");
  expect(request.value).toBe("");
  expect(input.value).toBe("");
  expect(container.textContent).toContain(m.artifact_approved({ device: "claimed" }));
});

it("does not enable approval when the pasted request is expired", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
  });
  vi.mocked(backend.InspectArtifactEnrollment).mockRejectedValueOnce(
    createAppError("enrollment_expired"),
  );
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  await click(container.querySelector("summary"));
  const request = defined(container.querySelector<HTMLTextAreaElement>("#artifact-request"));
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(
      request,
      "signed request",
    );
    request.dispatchEvent(new Event("input", { bubbles: true }));
  });
  typeInto(container.querySelector("#artifact-device"), "independently confirmed ID");
  await click(queryButton(m.artifact_inspectEnrollment()));
  expect(container.textContent).toContain(m.error_enrollment_expired());
  expect(defined(queryButton(m.artifact_approve())).disabled).toBe(true);
  expect(backend.AdmitArtifact).not.toHaveBeenCalled();
});

function alternatives(...edits: string[]) {
  const metadata = {
    name: "team.txt",
    mode: "text",
    mediaType: "text/plain",
    tags: ["release"],
    annotations: { owner: "ops" },
  };
  const candidates = [
    ...edits.map((commit) => ({ commit, metadata, size: 123 })),
    { commit: "deletion", metadata: null, size: 0 },
  ];
  return {
    files: [{ id: "item", path: "team.txt", state: "changed", versions: edits.length, candidates }],
    pending: 0,
    outbox: 0,
    recovery: [],
  };
}

it.each([
  { number: 1, chosen: "edit", publish: m.artifact_publishVersion },
  { number: 2, chosen: "deletion", publish: m.artifact_publishDeletion },
])(
  "publishes only the confirmed $chosen and reviews every version, including deletions",
  async ({ number, chosen, publish }) => {
    vi.mocked(backend.GetArtifacts)
      .mockResolvedValueOnce(alternatives("edit"))
      .mockResolvedValue({ files: [], pending: 0, outbox: 0, recovery: [] });
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    const review = defined(queryButton(m.artifact_reviewVersion()));
    await click(defined(review.closest("details")).querySelector("summary"));
    expect(review.disabled).toBe(true);
    for (const text of [
      "edit",
      "deletion",
      "team.txt",
      "text/plain",
      "release",
      "ops",
      m.artifact_candidateFile({ size: 123 }),
      m.artifact_candidateDeleted(),
    ]) {
      expect(container.textContent).toContain(text);
    }
    await click(labelledInput(m.artifact_candidate({ number })));
    await click(review);
    expect(defined(container.querySelector("dialog")).textContent).toContain(chosen);
    await click(queryButton(m.artifact_cancel()));
    expect(backend.ResolveArtifactCandidate).not.toHaveBeenCalled();
    await click(review);
    await click(queryButton(publish(), defined(container.querySelector("dialog"))));
    expect(backend.ResolveArtifactCandidate).toHaveBeenCalledWith(
      "/repo",
      "shown",
      "item",
      chosen,
      ["edit", "deletion"],
    );
    expect(queryButton(m.artifact_reviewVersion())).toBeNull();
    expect(backend.PullArtifact).not.toHaveBeenCalled();
  },
);

it("drops the selected version and reloads all candidates when confirmation races a new edit", async () => {
  vi.mocked(backend.GetArtifacts)
    .mockResolvedValueOnce(alternatives("edit"))
    .mockResolvedValue(alternatives("edit", "newer"));
  vi.mocked(backend.ResolveArtifactCandidate).mockRejectedValueOnce(createAppError("conflict"));
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  await click(labelledInput(m.artifact_candidate({ number: 1 })));
  await click(queryButton(m.artifact_reviewVersion()));
  await click(queryButton(m.artifact_publishVersion(), defined(container.querySelector("dialog"))));
  expect(container.querySelector("dialog")).toBeNull();
  expect(container.textContent).toContain("newer");
  expect(defined(queryButton(m.artifact_reviewVersion())).disabled).toBe(true);
  expect(defined(labelledInput(m.artifact_candidate({ number: 1 }))).checked).toBe(false);
});

it.each([false, true])(
  "previews all recovery edits before publishing, missing base %s",
  async (missingBase) => {
    const overview = { files: [], pending: 0, outbox: 0, recovery: ["old-commit"] };
    vi.mocked(backend.GetArtifacts)
      .mockResolvedValueOnce(overview)
      .mockResolvedValue({ ...overview, recovery: [] });
    vi.mocked(backend.PreviewArtifactRecovery).mockResolvedValue({
      commit: "old-commit",
      changes: [
        {
          id: "first",
          name: "config.json",
          path: "nested/local.json",
          size: 42,
          deleted: false,
          conflict: true,
          missingBase: false,
        },
        {
          id: "second",
          name: "",
          path: "removed.txt",
          size: 0,
          deleted: true,
          conflict: false,
          missingBase,
        },
      ],
    });
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    expect(queryButton(m.artifact_recover())).toBeNull();
    await click(queryButton(m.artifact_reviewRecovery()));
    expect(backend.PreviewArtifactRecovery).toHaveBeenCalledWith("/repo", "shown", "old-commit");
    const modal = defined(container.querySelector("dialog"));
    for (const text of [
      "first",
      "second",
      "old-commit",
      "config.json",
      "nested/local.json",
      "removed.txt",
      m.artifact_candidateFile({ size: 42 }),
      m.artifact_candidateDeleted(),
      m.artifact_recoveryConflict(),
    ]) {
      expect(modal.textContent).toContain(text);
    }
    expect(defined(queryButton(m.artifact_recover(), modal)).disabled).toBe(missingBase);
    await click(queryButton(m.artifact_cancel(), modal));
    expect(backend.RecoverArtifact).not.toHaveBeenCalled();
    expect(container.querySelector("dialog")).toBeNull();
    await click(queryButton(m.artifact_reviewRecovery()));
    expect(container.textContent.includes(m.artifact_recoveryMissing())).toBe(missingBase);
    await click(queryButton(m.artifact_recover()));
    expect(vi.mocked(backend.RecoverArtifact).mock.calls).toEqual(
      missingBase ? [] : [["/repo", "shown", "old-commit"]],
    );
    expect(container.querySelector("dialog") !== null).toBe(missingBase);
    expect(backend.PullArtifact).not.toHaveBeenCalled();
  },
);

it("warns only when the workspace history is near its limit", async () => {
  const overview = vi.mocked(backend.GetArtifacts);
  overview.mockResolvedValue({ files: [], pending: 0, outbox: 0, recovery: [] });
  await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
  expect(container.textContent).not.toContain(m.artifact_historyNearLimit());
  overview.mockResolvedValue({
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
    historyNearLimit: true,
  });
  await click(queryButton(m.artifact_refresh()));
  expect(container.textContent).toContain(m.artifact_historyNearLimit());
});
