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

`sync`, `restore` and `accept` take an advisory lock on `<state dir>/run.lock`, never opened through a symlink. The kernel drops it when the holder exits, so it is never stale. Ctrl+C and SIGTERM (and SIGHUP on Unix unless it was ignored when the process started) cancel a run and roll it back. After a SIGKILL or power cut, the leftover temporary home is removed by the next locked `sync`; only real directories with this tool's prefix, owned by you and marked with this state directory, are removed, and links are never entered.
