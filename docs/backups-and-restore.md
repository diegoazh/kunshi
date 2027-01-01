# Backups and restore

Backups are what make a failed sync of a Gentle AI™ profile recoverable. Read this page before relying on `restore`. A restore puts files back; it does not undo answers recorded by `kunshi review` or `kunshi accept`. A `review` backup also holds your review-rules template: if other profiles share it, restoring one profile's backup puts it back for them too.

If a `review` was cut short while saving (killed, power loss), do not restore by hand: the next command that changes something finishes saving your answers, or takes them back if they were not yet recorded and a file was changed in between. Restoring the backup that review took also takes its answers back.

## What a backup holds

Before a sync that may change a profile, the tool copies the files and directories the agent's driver lists as targets:

| Agent | Examples of targets |
| --- | --- |
| Claude Code | `CLAUDE.md`, `settings.json`, `skills/` |
| Codex | `AGENTS.md`, `config.toml`, `hooks.json` |
| OpenCode | `opencode.json`, `AGENTS.md`, `commands/` |

They go to `<state dir>/backups/<profile>/<UTC timestamp>/` with a `manifest.json` holding a SHA-256 for every file. Files are created private (0600, directories 0700; a protected access list on Windows).

::: warning Backups can contain tokens
For example `.claude.json` holds OAuth and session state. Keep the state directory private to your user. Contents of `.claude.json` are stored in backups but never printed.
:::

- A sync that changes nothing deletes its own backup. Any change or failure keeps it.
- The targets include `<root>/gentle-ai/` and `<root>/themes/` for Claude Code, and the [new top-level entries](/configuration#new-top-level-entries) earlier runs remembered. In those entries a rollback or restore only puts files back and never deletes: newer files stay and are named.
- Old backups are pruned, see [Pruning old backups](#pruning-old-backups). The backup of the last sync is never pruned, and neither is the backup of a sync that [did not finish](#backups-of-a-run-that-did-not-finish).
- If a sync fails after the backup, that profile is restored automatically and the others continue. Rollback restores whole files, so a write that a running agent made to the same file in between is lost. Avoid syncing during active sessions.

## Pruning old backups

**Auto-pruning is on by default and keeps the newest 10 backups of each profile.** After a sync of a profile ends `ok`, kunshi deletes that profile's older backups beyond the newest `keep`. The backup the sync just took counts as the newest. Nothing is pruned after a failed sync (every backup is kept).

Each profile has its own settings in the config, and kunshi writes them for you (see [Configuration](/configuration#backups-settings)):

```yaml
profiles:
  - name: personal
    root: ~/.claude
    backups:
      auto_prune: true
      keep: 10
```

To turn automatic pruning off for a profile set `auto_prune: false`. `keep` is an integer of at least 1; `0` or a negative number is a config error.

**The backup named by the profile's last-sync record (the one `status` prints) is always kept**, even when it is older than the newest `keep`. A sync that changed nothing deletes its own backup, as before.

The report of a sync says `removed 3 old backups (keeps 10)` and says nothing when nothing was removed. A backup that cannot be deleted is a warning, not a failed sync.

### Backups of a run that did not finish

A sync, and `accept`, mark the backup they take as soon as it exists, before gentle-ai runs or any file changes: it writes a small file named `unfinished` inside the backup folder. The run removes the marker when it reaches its end: it ended `ok`, or it failed and the rollback completed. If the run is killed (a crash, a power cut, Ctrl+C at the wrong moment), or if the rollback itself fails or is interrupted, the marker stays. That backup is then the only copy of the profile as it was before the half-written run.

**Automatic pruning never deletes a marked backup.** It does not count against `keep` either: the newest `keep` unmarked backups are kept as usual, and the marked ones stay on top of them. The report of a sync names each one it keeps. A marked backup is still an ordinary backup: `restore` accepts it, and the marker is ignored. `restore` does not remove the marker.

`kunshi status` prints a line for each marked backup, with the command to restore it. `kunshi backup prune` shows it with the label `(from a run that did not finish)` and applies the normal keep rule to it, so it is deleted only when it is older than the newest `keep` and you confirm (or pass `--yes`). Read the label before you confirm: after a crash the backup may be the one you want to restore.

### Pruning by hand

```sh
kunshi backup prune [--profile NAME ...] [--keep N] [--dry-run] [--yes] [--config PATH]
```

It works on every configured profile, or on the ones named with `--profile`, whatever `auto_prune` says. `--keep N` replaces each profile's `keep` for this run only. It first prints the plan, per profile what it keeps and what it would delete, with each backup's id, age and size, and the totals. Then it asks once, `Delete N backups (SIZE)? [y/N]`; the default is no. Without a terminal it deletes only with `--yes`, otherwise it prints the plan and exits 1. `--dry-run` only prints the plan. It takes the run lock, so it fails while a sync runs, except with `--dry-run`, which writes nothing and takes no lock.

Backup folders whose profile is not in the config (for example after `profile remove`) are listed as "not in the config" and are deleted only when you name them with `--profile NAME`; they keep `--keep` or 10, and the last-sync record, if one is left, still protects its backup.

To rename a profile and keep its backups, use [`profile rename`](/commands#profile-rename): the backups keep their IDs, `restore` takes them under the new name, and markers of unfinished runs and the protection of the last sync's backup move with them.

### What pruning deletes

Only folders that are direct children of `<state dir>/backups/<profile>/` and are named like a backup id (`20261203T190422Z`, `-2` after a collision). Anything else in that folder (a file, a folder with another name, a link) is left alone and reported. Each folder is removed through a directory handle that never follows a link or a Windows junction, and the path is checked again right before each deletion.

The first time a sync or `backup prune` finds a profile without the `backups` block it adds the block with the defaults (comments and key order are kept), prints one line saying so and does it before it runs or deletes anything. `sync --dry-run` writes nothing and says what it would add. When the config cannot be written the defaults are used and a warning is printed.

Backups may contain tokens, so deleting one is final: there is no trash.

## Restoring by hand

```sh
kunshi status --profile NAME          # lists the backup ids
kunshi restore --profile NAME --backup ID
```

`restore` puts back exactly the files of that backup and leaves files that are not in it alone. It never prunes new files and never removes the backup, so you can run it again.

## Restore rules

The manifest is **not trusted**. Before any write, the whole restore is rejected if:

- a blob name is not the generated form (digits only);
- a path is not absolute and clean;
- a path's real parent directory (symlinks resolved) is outside the profile's configured paths;
- an entry kind is unknown;
- the manifest holds a link at the profile root.

File modes are masked to permission bits.

### Confinement to the profile root

- Allowed paths are resolved **once**, before the first write. A link that a restore itself creates never widens them, in this run or a later one.
- Each path is checked again right before it is touched (before parent directories are created, before a write, chmod or removal, before a directory is pruned).
- Only the profile root is followed when it is itself a link, so a backup can still be put back after the root became one. `sync` refuses such a root. A link at any other allowed path is not followed.

### Links in the backup

Where a restored link points comes from the backup and cannot be judged, because a link normally points outside the root (into a dotfiles repository, for example). So `restore` creates it and reports every link it creates with its target (`created symlink <path> -> <target>`). **Read those lines** if the backup directory is not entirely yours.

A link that has an allowed path below it (a rule target behind it, for example):

- is put back only if it is **already there** with the recorded kind and target;
- otherwise it is not created, replaced or changed, nothing at or below it is written, removed or pruned, and the report names the link and its target and says you can create it by hand and restore again if that target is what you expect;
- the other files are still restored and the restore ends as incomplete (exit 1).

Names are compared by file identity, not only by spelling: a name that differs only in case from the parent of an allowed path counts as that parent on every system, also on a case-sensitive file system, and so does any name the file system treats as the same entry (Unicode forms, for example). Where in doubt it refuses. A link that turns out to be on the way to an allowed path only after it was created is removed again.

Backups taken before link records existed still restore.

### Partial failures

After validation, a file that cannot be written (on Windows, one held open by another process) does not stop the rest. The command fails with exit 1 and says the restore is incomplete. The message states only what failed, each count only when not zero:

- entries of the backup that could not be restored;
- files that should not exist and could not be removed;
- directories that could not be walked, where new files may therefore remain.

It lists each failed path with its reason and says where the backup is. What the restore did is printed on stdout; the error goes to stderr.

## Symlinks inside a profile

A managed file or directory (`CLAUDE.md`, `skills/`, `settings.json`, ...) may be a symlink, for example into a dotfiles repository. That never aborts a sync.

- **Backup.** The link itself is recorded and restored like any file. The backup also keeps a **copy of the linked content** under `<backup>/linked/<n>/` **for manual recovery only**. It is never restored automatically, because it may be shared with another profile or a dotfiles repository, and because gentle-ai may write through the link. Links found inside linked content are recorded and not followed. Sockets, FIFOs and devices are listed and never read. Copies are limited to 20000 files and 256 MiB per link; what could not be read is listed.
- **Post-rules never replace a link with a regular file.** A linked file is skipped and reported (`... is a symlink to ...: post-rules not applied`).
- **Rollback and restore** leave a link alone when it still has the same target, put it back when it was replaced by a regular file or an empty directory, and never delete a non-empty directory that took its place.
- **Windows.** A junction is handled like a symlink and restored as a junction (creating a symlink needs a privilege there). A manifest holding a junction cannot be restored on another operating system.

::: warning gentle-ai 5.3.0 and linked files
Stock gentle-ai 5.3.0 refused to read a symlinked instruction file or `settings.json` in the tests on macOS (`refusing to read symlink`) and failed the run, so that profile was rolled back. This tool never replaces the link. The report names the linked files and says what to do: replace the link with a regular file (copy the linked content over it) and run again. Linked directories such as `skills/` are read through.
:::
