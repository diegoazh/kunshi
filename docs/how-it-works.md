# How it works

kunshi decides **where** a Gentle AI™ run lands and **which post-rules** run afterwards. Gentle AI decides the content.

## The pipeline for one profile

1. **Preflight.** The root exists and is a real directory (not a symlink, on Windows not a junction). A default profile's root is the agent's default root. The binary exists. `gentle-ai version` is recorded.
2. **Backup** of the driver's targets (see [Backups and restore](/backups-and-restore)).
3. **Isolation proof and stock run.** The tool computes where gentle-ai will resolve its root given the exact environment about to be used, and refuses to run if that is not the profile root. It then runs `gentle-ai sync --agent <agent>` with `GENTLE_AI_NO_SELF_UPDATE=1`.
4. **Reconcile writes outside the root** (extra profiles). Whatever is left in the temporary home is classified by an allowlist: skipped, merged (Claude Code's `.claude.json` `mcpServers`) or discarded. An unknown path is discarded with the temporary home and named in a notice.
5. **Temporary paths** (extra profiles). In every file the run changed or created in the profile, the temporary home path is replaced with the real one. What cannot be fixed (linked content, an unreadable file, a file that is not text) is a notice.
6. **Post-rules.** The agent's own first (Claude Code `native_review`), then `rewrite_config_root_paths`, the instruction-file block filter, then the agent's own last (`output_style`, MCP guard).
7. **Verify.** Instruction-file markers parse, agent JSON files are valid, backup hashes are intact.

On failure after the backup, that profile is restored and the others continue.

## How review records answers

This part is advanced. You do not need it to use `kunshi review`.

`review` works out its questions from the files as they are now. Only new loose lines and new files or folders come from the record of the last sync, which keeps them until they are answered. Before applying, the questions are worked out again, and an answer about something that changed meanwhile is not applied.

| Question | Yes | No |
| --- | --- | --- |
| New marked block of the instruction file | added to `keep_blocks` | added to `drop_blocks` |
| New loose lines | added to `accepted_text` | not offered |
| New or changed file or folder | stays in the backups | left in place and not backed up (a `.log` or `.tmp` file is deleted); a fingerprint of what it held is recorded |
| New review-rules section | an `upstream-own:` line is added at the end of your template | added to `ignored_upstream_sections` |
| A section you adapted changed | merged into your template, new hash recorded | only the new hash is recorded |
| A section you adapted was removed | removed from your template and `adapted_sections` | your text stays |
| A section you copy was removed | its `upstream:` line is removed from your template | the last text replaces the line, listed in `adapted_sections` with the hash of an empty text |

The config records only a hash of the text an adapted section started from. To merge a later change, kunshi keeps those texts in `<state dir>/upstream/<profile>/`, and otherwise looks for them in the profile's backups. A text is used only when its hash matches the recorded one, so for a section adapted before kunshi kept the text, and no longer in any backup, you are shown both versions instead. A merge is made only when your changes and the new ones do not touch the same or neighbouring lines.

Before its first write, `review` stores `<state dir>/review-pending.json` with the content of each file before and after: your template, the records of refused files, and the config, written in that order, then whatever the post-rules rewrite. The file is removed when everything is done. A later run that finds it, and holds the run lock, decides like this:

| What it finds | What it does |
| --- | --- |
| A failed `review` that was putting things back, or a `restore` of its backup | takes the answers back |
| The config records the answers, compared by meaning, so comments and other edits do not matter | finishes |
| The config does not record them, and each file still holds its old or new content | finishes |
| The config does not record them, and a file was edited since | takes the answers back |

Finishing writes only the files that still hold their old content, and taking back only those that hold what `review` wrote, so a file edited since is never touched. A journal that cannot be used (it cannot be read, or its config file is gone) is moved aside, once, to `review-pending.json.set-aside-<time>`.

A refused file or folder is asked about again when a run of gentle-ai leaves it different from what was refused. The fingerprint is a hash of the files in it; logs, caches, temporary and lock files, databases, credentials, links and special files are left out, at most 500 files are counted and a file over 10 MiB counts by its size.

When profiles share a template, the same change is asked once, and a part is only removed from it when none of them still receives it. A separate file that text was moved into does not count its title as a new section.

## Default and extra profiles

| | Default profile | Extra profile |
| --- | --- | --- |
| Root | the agent's default root | any other root |
| `HOME` | your real `HOME`, as running gentle-ai by hand | a temporary `HOME` arranged so the profile root looks like the agent's config directory |
| Per-profile gentle-ai home | n/a | persistent under the state directory, seeded once from your real `~/.gentle-ai/state.json` |

For an extra profile nothing gentle-ai writes outside the profile reaches your real home. A default profile writes exactly what stock gentle-ai writes.

## Drivers per agent

Each agent is a self-contained driver. The engine, config loader, CLI, backup, leak scan and generic post-rules know nothing about a particular agent.

| | Claude Code | Codex | OpenCode |
| --- | --- | --- | --- |
| `agent` value | `claude-code` (default) | `codex` | `opencode` |
| Default root | `~/.claude` | `~/.codex` | `~/.config/opencode` |
| Instruction file | `CLAUDE.md` | `AGENTS.md` | `AGENTS.md` |
| Extra-profile isolation | temporary `HOME` with `.claude` linked to the root | `CODEX_HOME=<root>` | root named `opencode`: `XDG_CONFIG_HOME=<parent>`; other names: a temporary `.config/opencode` link |
| Private post-rules | `output_style`, `native_review`, `drop_mcp_duplicated_by_plugins` | none | none |

For OpenCode roots named `opencode`, the XDG parent is a real shared directory, so tool noise can land next to the profile; the tool reports `notice: new entries next to the profile root`. Prefer a root whose basename is not `opencode` when the parent is shared.

The design document, including the driver contract and how to add an agent, is [SPEC.md](https://github.com/diegoazh/kunshi/blob/HEAD/SPEC.md).

## Platform differences

| | macOS, Linux | Windows |
| --- | --- | --- |
| Directory link | symlink | junction, created natively (no administrator rights) |
| Path comparison | `EvalSymlinks` | final path of an open handle (junctions, 8.3 names and case resolved) |
| Private directories | mode 0700 | protected access list (current user, SYSTEM, Administrators) |
| Run lock | `flock` | `LockFileEx` |

On Windows, gentle-ai runs with `GODEBUG=winsymlink=0` (merged with your own `GODEBUG`, for that child only). Since Go 1.23 a junction is no longer reported as a symlink, and without this setting a Go program no longer recognises the junction used to point `.claude` at the profile root. It is a Go compatibility setting and may stop working in a future Go release.

## Run lock and interruption

`sync`, `review`, `restore` and `accept` take an advisory lock on `<state dir>/run.lock`, never opened through a symlink. The kernel drops it when the holder exits, so it is never stale. Ctrl+C and SIGTERM (and SIGHUP on Unix unless it was ignored when the process started) cancel a run and roll it back. After a SIGKILL or power cut, the leftover temporary home is removed by the next locked `sync`; only real directories with this tool's prefix, owned by you and marked with this state directory, are removed, and links are never entered.
