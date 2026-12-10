# Threat model

enbu keeps a team's environment files encrypted in storage the team chooses.
This page lists who it defends against, what each of them cannot do, and what
they can still do. Every design change checks itself against this table.

## Assets

- The values in each environment's files.
- Who belongs to the workspace and what each device may do (the signed Control).
- The files enbu writes into a member's folder.
- Each device's keys: the age identity and the signing key.

## Trust assumptions

- The `control_genesis` in `enbu.toml`, or in an invite code, came from the
  person who founded the workspace. Each device pins the first one it sees.
- The channel that carries an invite code and the fingerprint a new member
  reads back (a chat, a call) is not rewritten by someone else. An admin
  compares the full fingerprint before approving.
- The OS user account of a member is not compromised.

## Attackers

| Attacker | Cannot | Can still |
|---|---|---|
| Storage operator, or anyone who can only write to storage | Read values; become a member; get an unsigned or non-member revision accepted; roll a device back to an older state without it noticing | Post join requests (no authority; a flood of newer ones hides older requests until an admin deletes old or future-dated ones); flood storage with junk (junk Controls count toward the member history's limits: an admin watches `enbu storage usage` and runs `enbu storage refound` before they are reached, since past them nobody can load the history to found it again); hide new revisions (freeze); delete everything (devices report `rollback`; see the S3 versioning advice in [storage.md](storage.md)) |
| Member with write access, or one of their devices taken over | Read an environment the policy does not let them read; write into `.git`, editor, agent or tool settings that run commands (see the protected paths below); write a path a device has not confirmed; pass a variable to a command `enbu run` starts whose name the person running has not let pass on that device (a terminal prompt it remembers, or `--allow`), or one that changes what programs load (`PATH`, `LD_*`, `DYLD_*`, `NODE_OPTIONS`, ...) unless they pass `--allow` that time; remove history silently; keep writing an environment after losing the right to (a revision counts after that only when the Control that took the right away listed it) | Change the content of files others already confirmed (a script, a config file they run); delete an environment (it can be restored) |
| Admin | Let a device read an environment the admin cannot read, listed in the Control or not (`CheckWidening`): an admin without the member role cannot take it, nor approve a device that has it | Add and remove members, change roles and the policy, move storage, found the workspace again (every device then trusts the new genesis by itself, as it follows a policy change, unless the genesis lets someone read what the old Control head did not). Set aside the last revisions of a writer it removes or takes the right to write from, by not listing them (`Control.Takeovers`; the official client lists every head it sees, and signatures cannot tell an omission from a write that raced the change): every device then reads the environment without them, `enbu status` and the GUI's file list name them, who wrote them and whose change set them aside, and another admin can review them (`enbu history review`). Two admins removing each other leaves nobody able to change the Control: keep three admins |
| Removed member | Read anything written after the removal | Keep what they already read (`enbu history exposed` lists it: rotate those secrets). Disrupt storage while their storage credentials still work |
| Someone who rewrites the invite or fingerprint channel | — | Point a new member at a fake workspace, or get an admin to approve another device. Comparing the full 128-bit fingerprint over a second channel prevents it |
| Malware running as the same OS user | Take a TPM or Secure Enclave key off the device | Use keyring keys and the saved GitHub token (scoped to packages only); read files enbu saved in plain text in the folder |
| A future quantum computer | Decrypt stored ciphertext (ML-KEM-768 hybrid); forge signatures (ML-DSA-87 composite) | — |
| The member themselves, by accident | Commit a shared file (enbu adds each one to `.gitignore`); print values with `--json` | Lose their only device: nobody can decrypt. Keep a second device or a second member who can read every environment. enbu refuses a member or role change that would leave an environment nobody can read, unless it was purged (a device that cannot read it cannot tell, so it refuses); two admins changing at once can still each keep a reader and join into none |

## Protected paths

A pull never writes into version control folders (`.git`, `.hg`, `.svn`, `.jj`,
`.bzr`), editor and agent settings (`.vscode`, `.idea`, `.fleet`, `.zed`,
`.cursor`, `.claude`, `.devcontainer`, `.github`), hook folders (`.husky`,
`.lefthook`, `.mise`), nor files that run commands on entering a folder or
committing (`.envrc`, `mise.toml`, `.mise.toml`, `.tool-versions`,
`.pre-commit-config.yaml`, `lefthook.yml`) or change what Git does
(`.gitignore`, `.gitattributes`, `.gitmodules`), nor `enbu.toml`. Files a tool
reads only when someone runs it on purpose (`package.json`, `.npmrc`,
`Makefile`) can be shared: a new path is written only after the person
confirms it, and a changed file only replaces a copy enbu wrote.

## Out of scope

- CI or bots decrypting environments: keys are replaced only on a person's device.
- Availability of the storage service.
- Side channels on the device.
