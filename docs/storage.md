# Storage

Each workspace uses its own repository or bucket prefix. The project
descriptor `enbu.artifact.json` contains the URL, workspace ID, scope ID
and genesis digest. Keep credentials out of the descriptor.

## OCI

```bash
enbu init oci://registry.example.com/team/secrets
```

Generic registries use Docker credentials. GHCR uses `enbu auth login`.
Grant the intended accounts access to the package in GitHub as well as
approving their devices in enbu. Use `plain_http=true` only for an
isolated HTTP test registry.

Only Control and Commit roots are tagged. An OCI index and manifests
reference the associated data, including chunks. A client lists the roots
and locates layers through the manifests. Reading a listing does not
require downloading every data layer.

## S3

```bash
enbu init "s3://your-bucket/team/workspace?region=ap-northeast-1"
```

Create the bucket first. The AWS SDK uses its default credential chain.
For compatible services the URL also accepts `endpoint` and `path_style`.
Objects have immutable content-derived names under the chosen prefix.

## Retention

`enbu history prepare-prune` publishes a checkpoint and an inventory.
Review its Control digest before running `enbu history prune CONTROL`.
Only inventoried objects that are no longer needed can be removed. On
OCI the delete targets are tagged roots. Physical reclamation depends
on the provider. Retries recheck the active authority and references.
Keep storage backups consistent with the intended retention policy.

GHCR sign-in requests only `write:packages`, which also allows pulling.
This covers setup, enrollment, everyday changes (including `rm`) and
`prepare-prune`. When `history prune CONTROL` has verified the plan and
current permissions, it checks for remaining versions with the ordinary
read credential. A completed plan returns zero without requesting deletion
permissions again. When versions remain, the command requests
`read:packages` and `delete:packages` separately. Authorize with the active
GitHub account. The command reloads the workspace and re-verifies the
plan and permissions after authorization, before requesting any deletion.
The default policy requires an admin with write access to this environment;
GitHub also requires package admin access. enbu reuses this grant only
during that command and does not save it. This is not revocation at GitHub.

An explicit `GITHUB_TOKEN` still overrides sign-in; its permissions are
managed externally. Updating enbu does not narrow old grants. To retire a
previous broad authorization, revoke it in GitHub and sign in again on
each affected device. Normal sign-in rejects a response granting deletion
or other unexpected permissions; it does not store a more powerful token.
Both Device Flow requests specify scopes explicitly. The prune command
accepts `write:packages` in place of `read:packages` when GitHub normalizes
scopes, but only for the unsaved deletion credential. See [GitHub's scope
documentation](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/scopes-for-oauth-apps#normalized-scopes).

See [the protocol](../spec/artifact.md) for the wire layout and
[testing](testing.md) for local registry and S3 checks.
