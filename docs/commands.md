# Commands

These are the commands of kunshi, which runs the Gentle AI™ CLI for you.

```
kunshi init [--gentle-ai PATH] [--yes] [--config PATH]
kunshi profile discover [--yes] [--config PATH]
kunshi profile add NAME --root PATH [--agent AGENT] [--default] [--config PATH]
kunshi profile list [--config PATH]
kunshi profile remove NAME [--config PATH]
kunshi profile rename OLD NEW [--config PATH]
kunshi sync [--profile NAME ...] [--dry-run] [--verbose] [--config PATH]
kunshi review [--profile NAME ...] [--config PATH]
kunshi status [--profile NAME ...] [--config PATH]
kunshi restore --profile NAME --backup ID [--config PATH]
kunshi backup prune [--profile NAME ...] [--keep N] [--dry-run] [--yes] [--config PATH]
kunshi accept --profile NAME [--config PATH]
kunshi version
kunshi help
```

`kunshi version` prints `kunshi <version>` and exits 0; it needs no config file. The version is the module version of a `go install ...@vX.Y.Z` build, or `devel (<short commit>)` with `-dirty` added for a modified tree; release builds can set it with `-ldflags "-X github.com/diegoazh/kunshi/internal/cli.Version=X.Y.Z"`. `kunshi help` prints the usage; add `-h` to a command to list its options.

A config with no profiles is valid, but `sync` and `status` refuse it with "no profiles configured; add one with `kunshi profile discover` or `kunshi profile add NAME --root PATH`".

`--profile` can be repeated for `sync`, `review`, `status` and `backup prune`. `restore` and `accept` need exactly one. `--config` defaults to `~/.config/kunshi/config.yaml`.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | ok, with or without things to review |
| 1 | error: a profile failed (it was restored from its backup), bad usage or bad config |
| 2 | `status` only: it found drift, or the last sync of a profile failed or never finished |

## init

```sh
kunshi init [--gentle-ai PATH] [--yes]
```

Creates the config file. It fails if the file already exists and never overwrites it; to add installs to an existing config, use [`profile discover`](#profile-discover).

- **gentle_ai** is the `--gentle-ai` value, else `gentle-ai` found in your `PATH`, stored as an absolute path. If neither exists, `init` stops and asks for `--gentle-ai`. A `--gentle-ai` path that does not exist, is a directory or (on Linux and macOS) is not executable is refused right away, and nothing is created.
- **Installs** are found with the rules under [profile discover](#profile-discover). For each new one `init` asks `Add <root> (<agent>) as <name>? [Y/n]` and then `Name [<name>]:`; Enter keeps the proposed name, and an invalid or taken name is asked again. `--yes` accepts every install with the proposed names. With no terminal (stdin is a pipe, a file or `/dev/null`) and no `--yes`, `init` prints what it found and exits 1 without writing anything.
- A config with no profiles is valid: `init` writes one when nothing is found or you decline everything.
- The directory and the file are created private to your user (the file names a program that kunshi runs) and start with a comment that points to the [configuration](/configuration) page.

When it added at least one profile, it ends by suggesting `kunshi sync --dry-run` to preview. With none, it ends by pointing you to `kunshi profile discover` or `kunshi profile add NAME --root PATH`, because `sync` refuses a config without profiles.

## profile discover

```sh
kunshi profile discover [--yes]
```

Needs the config (without one it points you to `kunshi init`). Lists the installs it found, marks those whose root is already configured, and offers to add only the new ones, with the same questions and `--yes` as `init`. Nothing is written without confirmation.

An install is a directory that exists, holds at least one file or folder typical of that agent, and whose name does not look like a backup copy (`.bak`, `.old`, `.orig`, `-backup`, `-bak`, `legacy`, a trailing `~`). Where it looks:

| Agent | Candidates |
| --- | --- |
| `claude-code` | `~/.claude`, `~/.claude-*`, and `CLAUDE_CONFIG_DIR` when it is set to an absolute path |
| `codex` | `~/.codex`, `~/.codex-*`, and `CODEX_HOME` when absolute |
| `opencode` | `~/.config/opencode`, `~/.config/opencode-*`, and the same under `XDG_CONFIG_HOME` when it is absolute |

Typical files and folders (any one is enough): Claude Code `CLAUDE.md`, `settings.json`, `.claude.json`, `output-styles`, `projects`, `plugins`, `sessions`; Codex `config.toml`, `AGENTS.md`, `hooks.json`, `auth.json`, `sessions`, `gentle-ai`; OpenCode `opencode.json`, `opencode.jsonc`, `tui.json`, `AGENTS.md`, `.gentle-ai-default-agent.json`, `commands`, `plugins`, `skills`. kunshi only checks that they exist; it never reads their content.

`sync` accepts only real directories as roots. A candidate that is a symlink is therefore proposed as the real directory it points to (named after the link), and dropped when that directory is already listed on its own. When the real directory cannot be a profile, the candidate is skipped and `profile discover` says why.

The proposed name is the folder name without its leading dot (`~/.claude-work` becomes `claude-work`), reduced to the characters a name allows and suffixed `-2`, `-3`, ... when it is taken. The agent's standard root (`~/.claude`, `~/.codex`, `~/.config/opencode`) is proposed as that agent's `default` profile, unless the agent already has one.

## profile add

```sh
kunshi profile add NAME --root PATH [--agent AGENT] [--default]
```

Adds one profile to the config. `--agent` is `claude-code` (the default), `codex` or `opencode`. The usual config rules apply (name characters, no duplicate name, one `default` per agent, absolute root after `~` expansion), plus two at add time: the root must not be used by another profile, and a `--default` profile must use the agent's standard root, as `sync` requires. A root that is a symlink (or a junction on Windows) is refused with the same message `sync` gives: configure the real directory. A root under your home is written as `~/...`.

If the root folder does not exist yet, a warning goes to stderr and the profile is added anyway.

## profile list

```sh
kunshi profile list
```

Prints the columns NAME, AGENT, ROOT and DEFAULT. With no profiles it suggests `kunshi profile discover` or `kunshi profile add NAME --root PATH`.

## profile remove

```sh
kunshi profile remove NAME
```

Removes the profile from the config and nothing else: not its folder, not the state directory, not its backups (they stay in the state directory). Removing the last profile is allowed; an unknown name is an error.

## profile rename

```sh
kunshi profile rename OLD NEW
```

Renames a profile in the config and carries its history, which the state directory keeps under the profile's name: the backups, the last-sync record, the per-profile gentle-ai home and the stored upstream records. The profile's folder, agent, default flag, post-rules and backup settings stay as they are, and so do the backup IDs and the backed-up files; only the profile name recorded in each backup's manifest changes. Afterwards `status` and `restore` work under the new name. Changing `name:` by hand leaves that history behind.

It prints the old and new name and what moved. A backup whose manifest is corrupt or names another profile moves with the rest, unaltered, and is listed.

Everything is checked before the first change, and on any of these nothing changes:

- OLD is not in the config;
- NEW is not a valid name, is the same as OLD, or is another profile's name (also when only the case differs);
- the state directory already holds anything under NEW, for example the backups left by `profile remove`. State is never merged or overwritten: move or delete it first;
- a folder or file to be moved is a symlink or a junction, or is not of the expected type;
- a backup manifest exists but cannot be read (permissions, disk error);
- the config path holds a control character or is not valid UTF-8.

The state directory itself may be a symlink: that is supported, and only links inside it are refused.

gentle-ai's own backups, under `gentle-ai-home/<name>/backups` in the state directory, move with the folder but keep the old path in their manifests. kunshi's backups are not affected.

A change of case only (`Work` to `work`) is allowed.

An interrupted rename is dealt with for you: it is undone, or, if it had already taken effect, completed. A failed step is undone at once; after a killed process, the next `sync`, `review`, `restore`, `accept`, `backup prune` or profile command that changes something does it first and says so (`status`, `profile list` and dry runs only read). A command refuses only when that is not possible, for example because it uses another `--config` than the rename did, and says why.

All profile commands and `init` take the same run lock as `accept` around the edit, so two of them (or a `sync`) never overwrite each other's change; a second one fails at once and names the holder. When `init` or `profile discover` would ask questions, they check the lock first and fail before the first one, so your answers are never lost to a running `sync`; the lock is not held while you answer, only for the write. `profile discover` and `profile list` also take it, briefly, to read the config, so while another run holds it they fail with the same message. They edit the file in place: comments and key order are kept (quoting and blank lines may be normalized), the file keeps its mode, the result is validated with the same parser as every other command before an atomic replace, and on any error the file is untouched.

## sync

Runs `gentle-ai sync --agent <agent>` for each profile (default profile first, then extras in config order), then the profile's post-rules. A failing profile is restored from its backup and the others continue. See [How it works](/how-it-works) for the steps.

**`--dry-run`** passes gentle-ai's `--dry-run`, takes no backup, writes no state and no profile file, and reports what the post-rules would do on the current files. It does not promise that nothing on the machine is written: gentle-ai runs its own probes even in a dry run (for example `opencode --version`), and for a default profile they run with your real `HOME`.

A sync prints one line per profile with its result, and the error of a failed one (what failed, whether the profile was restored and the backup ID). A sync never stops to ask anything. When there is something to decide, its last line says how many and what to run:

```text
kunshi sync with gentle-ai 5.4.0
main: ok
work: ok (no changes)

3 things to review: kunshi review
```

Messages that have nothing to answer, such as a warning, are listed above that line under `Notes:`, in plain words. `--verbose` and the last-sync record list every item.

**`--verbose`** adds every step of each profile; `--dry-run` implies it. A sync that changes nothing deletes its own backup. Any change or failure keeps it.

After a profile ends `ok`, the sync prunes that profile's old backups when its `backups.auto_prune` is on (the default): it keeps the newest `backups.keep` (10 by default) and always the backup of the last sync, and reports `removed 3 old backups (keeps 10)`. A profile that ends failed or rolled back is never pruned. A sync that finds profiles without a `backups` block adds it with the defaults before it runs anything and prints one line (`added backups settings to profiles personal, work (auto_prune: true, keep: 10); edit <config path> to change them`); with `--dry-run` it writes nothing and says `would add backups settings to ...`.

`sync` (not `--dry-run`) takes a lock: a second concurrent run fails at once, says that kunshi is already running (for example a review waiting for your answers) and names its pid. Ctrl+C and SIGTERM (and SIGHUP on Unix unless it was ignored when the process started) cancel the run, roll back the running profile, remove its temporary home and exit 1; profiles that had not started are reported as skipped.

## review

```sh
kunshi review
```

Answers what `sync` left to decide, one question at a time. Each screen says in one sentence what changed, shows the lines removed (`-`) and added (`+`), and offers the answers. Move with the Up and Down arrows and press Enter:

```text
personal · 1 of 3

gentle-ai added a new part to its review rules: "Scope check".

    + ## Scope check
    + 
    + Look at the scope before starting.

  > Yes, add it to my rules
    No, I don't want it
    Decide later
  Up/Down to move, Enter to choose, q to quit without changing anything
```

- **Yes** takes the change. Where you had rewritten a text in your own words, kunshi puts the change into your text. If the change is in lines you had also changed, or kunshi no longer has the older text to compare with, it shows both versions and you choose one.
- **No** keeps things as yours, and you are not asked again. For a part you had rewritten, you are asked again only if it changes again.
- **Decide later** leaves the question pending.

When gentle-ai removes a part of its review rules that you copy as it is, you are asked whether to remove it from your rules too. "No" keeps its last text as your own, and you are asked again only if gentle-ai brings the part back. If that last text can no longer be found, only "Yes" and "Decide later" are offered. Until you answer, your review-rules file stays as it was.

**Enter alone never removes your text.** Where "Yes" would take text out of your files, the option that keeps it is the one already selected. If profiles share a review-rules template, the question names them, and a part that one of them still receives is not removed. A part you copy that only some of them receive is a note for the others, not a mistake. If your answers for two of them cannot both be in the shared file, one is applied (keeping text wins over changing it, and changing over removing; between two texts, the first) and the other is shown as not applied, with the reason, and not recorded. kunshi only asks about removing a part that gentle-ai has sent that profile before; otherwise it just says there is nothing to compare with.

Some questions offer no "No", because saying no could not be kept: new loose lines in the instruction file (they are written again at every sync), and a marked section that may be yours. For a new file or folder, "No" leaves it where it is and stops backing it up; only a `.log` or `.tmp` file is deleted, and the answer says so. If a later sync changes something you said "No" to, you are asked again. Changes you make yourself do not count, and neither do files that change by themselves (logs, caches, temporary files), databases or credentials, which kunshi does not open for this.

After the last question kunshi shows your answers, takes a backup and applies them all together. If anything fails, everything is put back. Quitting earlier with `q`, Esc or Ctrl+C changes nothing. Without a terminal, `review` only lists the questions and exits 0.

**One key, one question.** What you type before a question is on screen is ignored. When the lines shown are longer than the screen, the question is repeated next to the answers.

**If it is interrupted while saving.** kunshi first records everything it is about to write, and writes your config file last. If the run is killed in between, `status` says so, and the next command that changes something (`sync`, `review`, `restore`, `accept`, `backup prune` or a profile command) deals with it first. Once your config file records the answers, they are kept, and later edits of yours are left alone. Before that, the remaining writes are made, or, if you changed one of those files meanwhile, what was written is taken back and you are asked again. A file you changed is never overwritten.

**Undoing.** `kunshi restore` with the backup ID that `review` printed puts the files back, but it does not undo the answers kunshi recorded, so you are not asked again.

**If a file cannot be read.** When your config file has a mistake, `review` changes nothing, names the file and says what is wrong. A mistake in the review-rules template or the instruction file of one profile skips only that profile: `review` names it, goes on with the others and exits 1.

**Advanced.** Answers are written to your config file (`keep_blocks`, `drop_blocks`, `accepted_text`, `ignored_upstream_sections`, `adapted_sections`) and to your review-rules template; see [How it works](/how-it-works#how-review-records-answers). Editing those files by hand is still supported and is never needed to answer a question.

## status

Per profile: the last sync (time, status, gentle-ai version, backup id or "no backup kept (nothing changed)"), post-rule drift in the current files, and the available backups. It never writes and takes no lock.

When a backup was taken by a run that did not finish (it was killed, or its rollback failed), `status` adds a line for it: `backup 20261218T101500Z is from a run that did not finish; restore it with kunshi restore --profile NAME --backup 20261218T101500Z if the profile looks wrong`. That line is a note, not drift, and does not change the exit code: a last sync that failed or never finished already gives exit 2, and a later sync that ended well leaves the profile in a known state. See [Backups of a run that did not finish](/backups-and-restore#backups-of-a-run-that-did-not-finish).

A last sync that failed or never finished is reported as drift (exit 2). The record cannot tell a sync running right now from one that was interrupted, so check for a running process before restoring. When there is something to decide it shows the same line as `sync` (`1 thing to review: kunshi review`); other messages of the last sync are shown as `note:`. Neither changes the exit code.

## restore

```sh
kunshi restore --profile NAME --backup ID
```

It does not undo answers recorded by [`review`](#review) or `accept`. Puts back exactly the files of a backup this tool took, after verifying every SHA-256, writing only inside the profile's configured paths. It never prunes and never removes the backup. The full rules are on [Backups and restore](/backups-and-restore).

## backup prune

```sh
kunshi backup prune [--profile NAME ...] [--keep N] [--dry-run] [--yes] [--config PATH]
```

Deletes old backups by hand. For each configured profile (or the ones named with `--profile`) it keeps the newest `keep` backups of the config, or `--keep N` (an integer of at least 1) for this run only, and always the backup of the profile's last sync. It ignores `auto_prune`: running it is the request. It prints the plan first, per profile what it keeps and what it would delete with each backup's id, age (for example `48 days old`) and size, plus the counts and sizes per profile and in total, and then asks `Delete N backups (SIZE)? [y/N]` (default no) on a terminal. Without a terminal it needs `--yes`, otherwise it prints the plan and a hint and exits 1 without deleting. `--dry-run` prints the plan and deletes nothing. With nothing to delete it says so and exits 0. If a backup cannot be deleted the others still go, a warning names it and the exit code is 1.

A backup taken by a run that did not finish is shown with the label `(from a run that did not finish)`, on its `keep` or `delete` line. It follows the normal keep rule: it is deleted only when it is older than the newest `keep`, and only after you confirm or pass `--yes`, like any other backup in the plan. Automatic pruning after a sync never deletes it.

Backup folders whose name is not a configured profile are listed as "not in the config" and deleted only when named with `--profile NAME` (they keep `--keep` or 10). Like `sync`, it adds a missing `backups` block with the defaults to the config first, and it takes the run lock: while another run holds it, it fails with the same message. `--dry-run` writes nothing, so like `sync --dry-run` it takes no lock and works while another run holds it (it still prints `would add backups settings to ...` for a missing block). Backups may contain tokens and a deletion is final. Details: [Backups and restore](/backups-and-restore#pruning-old-backups).

## accept

```sh
kunshi accept --profile NAME
```

Records as seen what it can and keeps your own text, without asking. Questions about parts gentle-ai removed from its review rules stay until answered in `review`. To decide item by item, use [`review`](#review).

**Advanced.** It records in your config what you reviewed, so the notices stop: new text lines go to `accepted_text`, blocks in neither list are added to `keep_blocks` (they stay in the file, as they already do), upstream headings that are not imported or adapted go to `ignored_upstream_sections`, and adapted sections get their new upstream hash. It does not stop the notice about a `keep_blocks` entry that is not found: remove the entry from `keep_blocks` yourself if the block is gone for good. Comments and key order in the config are kept. It then reapplies the post-rules from a fresh backup.

A heading the template imports that is missing upstream, or a forbidden phrase in an imported section, leaves your review-rules file as it is; `accept` cannot fix that, change the template.

## Terminal output

Everything printed goes through one writer that replaces terminal control characters (ESC, OSC and other C0 or C1 controls, carriage returns, Unicode bidirectional overrides) and invalid UTF-8 with a visible escape such as `\x1b`, because file names, link targets and gentle-ai output are external text. Line breaks, non-ASCII text and Windows backslashes are left alone.
