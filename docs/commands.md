# Commands

These are the commands of kunshi, which runs the Gentle AI™ CLI for you.

```
kunshi sync [--profile NAME ...] [--dry-run] [--config PATH]
kunshi status [--profile NAME ...] [--config PATH]
kunshi restore --profile NAME --backup ID [--config PATH]
kunshi accept --profile NAME [--config PATH]
kunshi version
kunshi help
```

`kunshi version` prints `kunshi <version>` and exits 0; it needs no config file. The version is the module version of a `go install ...@vX.Y.Z` build, or `devel (<short commit>)` with `-dirty` added for a modified tree; release builds can set it with `-ldflags "-X github.com/diegoazh/kunshi/internal/cli.Version=X.Y.Z"`. `kunshi help` prints the usage; add `-h` to a command to list its options.

`--profile` can be repeated for `sync` and `status`. `restore` and `accept` need exactly one. `--config` defaults to `~/.config/kunshi/config.yaml`.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | ok |
| 1 | error: a profile failed (it was restored from its backup), bad usage or bad config |
| 2 | needs_review: `sync` or `accept` found something undecided; `status` found drift, or the last sync of a profile failed or never finished. A failure in any profile wins over 2. |

## sync

Runs `gentle-ai sync --agent <agent>` for each profile (default profile first, then extras in config order), then the profile's post-rules. A failing profile is restored from its backup and the others continue. See [How it works](/how-it-works) for the steps.

**`--dry-run`** passes gentle-ai's `--dry-run`, takes no backup, writes no state and no profile file, and reports what the post-rules would do on the current files. It does not promise that nothing on the machine is written: gentle-ai runs its own probes even in a dry run (for example `opencode --version`), and for a default profile they run with your real `HOME`.

A sync that changes nothing says `instruction_file: unchanged` and deletes its own backup. Any change, `needs_review` or failure keeps it.

`sync` (not `--dry-run`) takes a lock: a second concurrent run fails at once and names the holder's pid. Ctrl+C and SIGTERM (and SIGHUP on Unix unless it was ignored when the process started) cancel the run, roll back the running profile, remove its temporary home and exit 1; profiles that had not started are reported as skipped.

## status

Per profile: the last sync (time, status, gentle-ai version, backup id or "no backup kept (nothing changed)"), post-rule drift in the current files, and the available backups. It never writes and takes no lock.

A last sync that failed or never finished is reported as drift (exit 2). The record cannot tell a sync running right now from one that was interrupted, so check for a running process before restoring. Items a sync held out of the instruction file are reported from the pending record until `accept` resolves them.

## restore

```sh
kunshi restore --profile NAME --backup ID
```

Puts back exactly the files of a backup this tool took, after verifying every SHA-256, writing only inside the profile's configured paths. It never prunes and never removes the backup. The full rules are on [Backups and restore](/backups-and-restore).

## accept

```sh
kunshi accept --profile NAME
```

The review step after a run ended `needs_review`. It records in your config what you reviewed: held-out text lines go to `accepted_text`, undecided blocks are added to `drop_blocks` (unless you already moved them to `keep_blocks`), undecided review headings go to `ignored_upstream_sections`, and adapted sections get their new upstream hash. Comments and key order in the config are kept. It then reapplies the post-rules from a fresh backup.

A missing template placeholder heading or a forbidden phrase in an imported section is a failure (exit 1) that `accept` cannot fix: change the template.

## Terminal output

Everything printed goes through one writer that replaces terminal control characters (ESC, OSC and other C0 or C1 controls, carriage returns, Unicode bidirectional overrides) and invalid UTF-8 with a visible escape such as `\x1b`, because file names, link targets and gentle-ai output are external text. Line breaks, non-ASCII text and Windows backslashes are left alone.
