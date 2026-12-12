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

See [the protocol](../spec/artifact.md) for the wire layout and
[testing](testing.md) for local registry and S3 checks.
