import { expect, it } from "vite-plus/test";
import { mockBackend as service } from "./mock-backend";
import { defined, nth } from "../test/must";

it("keeps tracking, publication and removal within one preview folder", async () => {
  const original = await service.GetRepoStatus();
  const path = "/demo/new";
  await service.SelectRepository(path);
  await service.InitArtifact(path, "s3://bucket/demo");
  const selection = defined((await service.GetRepoStatus()).artifact);
  await expect(service.InitArtifact(path, "s3://other")).rejects.toThrow("conflict");
  await service.TrackArtifact(path, selection, "settings");
  await service.PushArtifacts(path, selection);
  const row = nth((await service.GetArtifacts(path, selection)).files, 0);
  expect(row.versions).toBe(1);
  await service.RemoveArtifact(path, selection, row.id, row.path, defined(row.base));
  expect((await service.GetArtifacts(path, selection)).files).toEqual([]);
  await service.SelectRepository(defined(original.path));
  await expect(service.PushArtifacts(path, selection)).rejects.toThrow("conflict");
});
