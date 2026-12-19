import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";
import {
  container,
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

async function click(label: string) {
  await act(async () => defined(queryButton(label)).click());
  await settle();
}

it.each([
  ["path", "/other", "shown"],
  ["selection", "/repo", "other"],
])(
  "keeps successful approval visible after a read error but not after changing %s",
  async (_, path, selection) => {
    const mock = vi.mocked(backend);
    mock.GetArtifacts.mockResolvedValue({ files: [], pending: 0, outbox: 0, recovery: [] });
    mock.InspectArtifactEnrollment.mockResolvedValueOnce({
      comparison_code: "012345",
      expires_at: "2027-01-01T03:00:00Z",
    });
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    const summary = defined(container.querySelector("summary"));
    await act(async () => summary.click());
    const request = defined(container.querySelector<HTMLTextAreaElement>("#artifact-request"));
    const document = "fixture approval document";
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(
        request,
        document,
      );
      request.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await click(m.artifact_inspectEnrollment());
    const device = "confirmed-device";
    typeInto(container.querySelector("#artifact-device"), device);

    mock.GetArtifacts.mockRejectedValueOnce(createAppError("unavailable"));
    await click(m.artifact_approve());
    const receipt = m.artifact_approved({ device });
    expect(mock.AdmitArtifact).toHaveBeenCalledExactlyOnceWith("/repo", "shown", document, device);
    expect(container.textContent).toContain(receipt);
    expect(container.textContent).toContain(m.error_unavailable());
    expect(queryButton(m.artifact_approve())).toBeNull();

    await click(m.artifact_refresh());
    expect(container.textContent).toContain(receipt);
    expect(container.textContent).not.toContain(m.error_unavailable());
    expect(defined(queryButton(m.artifact_approve())).disabled).toBe(true);
    expect(mock.AdmitArtifact).toHaveBeenCalledOnce();

    await renderAndSettle(<Artifacts path={path} selection={selection} />);
    expect(container.textContent).not.toContain(receipt);
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    expect(container.textContent).not.toContain(receipt);
    expect(mock.AdmitArtifact).toHaveBeenCalledOnce();
  },
);
