# Security policy

## Supported versions

kunshi is new and pre-1.0. Only the latest release (or, before the first release, the latest commit on the default branch) receives security fixes.

## Reporting a vulnerability

Please report privately through GitHub's private vulnerability reporting: open the repository's **Security** tab and choose **Report a vulnerability**. Do not open a public issue for a suspected vulnerability.

Please include:

- what you found and what an attacker could achieve;
- the version or commit, your operating system and CPU architecture, and the Gentle AI™ (`gentle-ai`) version if relevant;
- steps to reproduce, ideally with a minimal config and a minimal backup manifest or directory layout;
- anything you already tried.

Do not include real tokens, or the contents of a real `.claude.json` or backup.

## What to expect

This is a personal project maintained on a best-effort basis. I will try to acknowledge a report within a few days and to say whether I can reproduce it, but I cannot promise a response time or a fix date. Credit is given if you want it.

## Security model

The full description is in the [Security page](https://diegoazh.github.io/kunshi/security) of the documentation.

**Trusted:** the `gentle_ai` binary named in the config (it is executed with your rights on every sync), the config file, and the state directory, which may hold tokens inside backups.

**Guarantees the tool aims for, each covered by tests:**

- Restore treats the backup manifest as untrusted: paths must be absolute and clean with their real parent inside the profile's configured paths, checked before any write and again before each path is touched. A link a restore creates never widens the allowed area.
- Links and junctions: a link with an allowed path below it is not created, replaced or followed unless it is already on disk with the recorded target; a link at the profile root is refused. Names are compared by file identity as well as spelling.
- The state directory, backups and temporary homes the tool creates are private (0700/0600, a protected access list on Windows). An existing state directory is never changed, only reported when other accounts can read it.
- Each extra profile runs under a temporary `HOME`, isolation is proven before the run, unknown writes outside the profile root are discarded with the temporary home and named in a notice, and the temporary home path is replaced with the real one in the text files the run changed (what cannot be fixed is named in a notice).
- A new top-level entry of a profile is added to its backups only when gentle-ai lists a file in it among those it changed, and never while it holds databases, credentials, links, special files or a git repository. A rollback or restore never deletes anything in such an entry.
- Content behind a symlink is copied into the backup for manual recovery only and is never restored automatically.
- The tool makes no network connections of its own.

**Known limits:**

- A link created by restore points where the backup says; this cannot be judged, so each one is reported with its target.
- Another process of the same user changing a profile during a sync or restore is not defended against.
- Backups may contain tokens. Old ones are pruned after a successful sync (the newest 10 per profile by default, `backups.auto_prune: false` turns it off) or with `kunshi backup prune`; the backup of the last sync is always kept. Pruning deletes through directory handles and never follows a link.
- Not yet run: Windows amd64, Linux amd64 on real hardware, file symlinks on Windows without privilege, cancel-by-signal on Windows.
