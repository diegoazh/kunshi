# Backups and restore

Backups are what make a failed sync of a Gentle AI™ profile recoverable. Read this page before relying on `restore`.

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

- A sync that changes nothing deletes its own backup. Any change, `needs_review` or failure keeps it.
- Backups are **never pruned automatically**. Delete old ones yourself: `rm -r <state dir>/backups/<profile>/<id>`. (Pruning is on the [Roadmap](/roadmap).)
- If a sync fails after the backup, that profile is restored automatically and the others continue. Rollback restores whole files, so a write that a running agent made to the same file in between is lost. Avoid syncing during active sessions.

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
