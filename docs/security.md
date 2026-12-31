# Security

This page covers a tool that runs the Gentle AI™ CLI on your machine.

How to report a vulnerability is in [SECURITY.md](https://github.com/diegoazh/kunshi/blob/HEAD/SECURITY.md): use GitHub's private vulnerability reporting (Security tab, "Report a vulnerability"). This page describes the model.

## What you trust

- **The `gentle_ai` binary.** It is executed with your rights on every sync. Point it at a binary you trust and keep your config file writable by you alone.
- **The state directory.** Backups may contain tokens. Keep it private to your user.

## Guarantees

| Area | What is checked |
| --- | --- |
| Restore confinement | The manifest is not trusted. Every path must be absolute and clean, with its real parent inside the profile's allowed paths, checked before any write and again right before each path is touched. A link a restore creates never widens the allowed area. |
| Links and junctions | A link with an allowed path below it is not created, replaced or followed unless it is already on disk with the recorded kind and target. A link at the profile root in a manifest is refused. Only the profile root is followed when it is itself a link. |
| Name comparison | By file identity as well as spelling, so case variants and names the file system treats as the same entry are caught, also on case-sensitive file systems. |
| Private permissions | State directory, backups and temporary homes created by the tool are 0700/0600 (a protected access list on Windows). An existing state directory is never changed; if other accounts can read it, `sync` prints a `warning:`. |
| Temporary HOME | Isolation is proven before each run; anything left outside the profile root is classified by an allowlist, and unknown paths are discarded with the temporary home and named. Cleanup works through directory handles and never follows a directory swapped for a link. |
| Temporary paths | Files a run changed in an extra profile have the temporary home path replaced, atomically and never through a link; what cannot be fixed is named in a notice. |
| New top-level entries | Added to backups only when gentle-ai lists a file in them, and never while they hold databases, credentials, links, special files or a git repository. A rollback or restore never deletes anything in them. |
| Linked content | The backup copies the content a link leads to for manual recovery only. It is never restored automatically. |
| Run lock | One mutating run at a time; the lock file is never opened through a link. |
| Terminal output | External text (file names, link targets, gentle-ai output) is neutralised before it reaches a terminal. |

## Known limits

- A link that `restore` creates points where the backup says. This cannot be judged, so every created link is reported with its target. Read those lines if the backup directory is not entirely yours.
- Another process of the same user that changes a profile while a sync or restore runs is not defended against. Pruning and temporary-home removal are hardened against swapped directories (tested on unix); the file writes of a restore still go by path.
- Rollback restores whole files; a concurrent write by a running agent to the same file is lost.
- Backups may contain tokens. Pruning deletes old ones (see [Backups and restore](/backups-and-restore#pruning-old-backups)) but never follows a link, and never touches anything that is not a backup folder directly under the profile's backups folder.
- `--dry-run` writes nothing of its own, but gentle-ai's probes may write logs, caches and Go telemetry files in the real home.
- On Windows an open temporary home can stay busy for a few seconds; removal retries, then warns and leaves it for the next sync.
- File symlinks on Windows without privilege have not been exercised (tests skip).

The tool makes no network connections of its own.
