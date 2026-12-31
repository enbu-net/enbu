# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through
[GitHub's private vulnerability reporting](https://github.com/enbu-net/enbu/security/advisories/new),
not in a public issue. Include the version (`enbu --version`), the platform and
the steps to reproduce. We aim to answer within a week.

## Supported versions

Only the latest release gets security fixes. enbu makes breaking changes
between releases when security needs them.

The experimental `enbu-next` client is not part of a release and has had no
independent audit. Please report problems in it the same way, and do not use it
for data you cannot lose.

## What enbu protects

[docs/threat-model.md](docs/threat-model.md) lists who enbu defends against,
what each of them cannot do, and what remains possible.
