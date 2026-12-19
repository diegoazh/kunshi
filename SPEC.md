# kunshi: design

## Problem

`gentle-ai` works on the standard location of each coding agent: Claude Code under `~/.claude`, Codex under `~/.codex`, OpenCode under `~/.config/opencode`. kunshi is for people who keep several installations of the same agent (for example a personal and a work Claude Code profile) and want to run the stock `gentle-ai` for each of them, with per-profile adjustments (which instruction blocks to keep, which output style to use) kept in one place.

kunshi runs the **stock, unmodified `gentle-ai` binary** of the upstream Gentle AI™ project (Gentle AI™ is a trademark of Alan Buscaglia; kunshi is independent and not affiliated with it) once per configured profile and then applies declarative per-profile post-rules. gentle-ai decides the content; kunshi decides only where it lands and which post-rules run. Anything gentle-ai adds in a later release reaches every profile without a change here.

Non-goals: reimplementing gentle-ai behavior, patching or forking it, network access of its own, per-profile model or persona settings beyond what post-rules express.

## Design in one page

* A **profile** is one agent installation: a name, an `agent` (`claude-code`, `codex` or `opencode`), a config `root`, and optional post-rules.
* Each agent is a self-contained **driver** package. The engine, config loader, CLI, backup, reconciliation, leak scan and generic post-rules know nothing about any particular agent.
* A **default profile** (at most one per agent) uses the agent's default root and runs with the real `HOME`, exactly as running gentle-ai by hand.
* Every other profile (**extra**) runs under a **temporary `HOME`** that is arranged so gentle-ai resolves the profile root as the agent's config directory. Nothing gentle-ai writes can land in the real home unnoticed: whatever appears in the temporary home is classified by an allowlist and anything unknown fails the profile.
* Before every run the engine proves the isolation: it asks the driver where gentle-ai will resolve its root given the environment about to be used, and refuses to run if that is not the profile root.
* Failure after the backup restores the profile from it; other profiles continue.

## Package map

| Package | Role |
| --- | --- |
| `cmd/kunshi` | entry point; blank-imports `internal/agents/all`; cancels the run on SIGINT, SIGTERM, SIGHUP (set per OS in `signals_*.go`) |
| `internal/cli` | argument parsing, `sync`, `status`, `restore`, `accept`, exit codes; wraps stdout and stderr in `internal/safetext` |
| `internal/safetext` | the one place that neutralises external text before it reaches a terminal |
| `internal/config` | YAML schema, validation, `accept` edits; agent-neutral |
| `internal/engine` | per-profile pipeline: preflight, backup, isolated run, reconcile, leak scan, rules, verify, rollback |
| `internal/agents` | `Driver` and `Rules` interfaces, registry (`Register`, `Lookup`, `IDs`), `NoRules`, `RejectUnknown` |
| `internal/agents/all` | the single registration point (one line per agent) |
| `internal/agents/claudecode` | Claude Code driver and its rules: output style, native review, MCP plugin-duplicate guard |
| `internal/agents/codex` | Codex driver |
| `internal/agents/opencode` | OpenCode driver |
| `internal/gaexec` | runs gentle-ai: environment construction, temporary HOME, per-OS home variables, `WaitDelay` so a grandchild holding the output pipe cannot hang the exit |
| `internal/link` | directory links: symlink on unix; on Windows a junction created natively (`FSCTL_SET_REPARSE_POINT`, no shell), with both paths cleaned, the target required to be an existing directory, the result verified and nothing left behind on failure |
| `internal/reconcile` | classification of writes outside the profile root; the shared allowlist |
| `internal/postrules` | generic rules: instruction-file block filter, root-path rewrite, unknown-text hold-out |
| `internal/leak` | scan of written files for the temporary home path |
| `internal/backup` | backups with SHA-256 manifest, copies of linked content for manual recovery, restore (the manifest is validated, not trusted) |
| `internal/runlock` | run lock: `flock` on unix, `LockFileEx` on Windows; `run.lock` is opened with `O_NOFOLLOW` (Windows: `FILE_FLAG_OPEN_REPARSE_POINT` and a check of the handle) and refused when it is a symlink, a junction or any other reparse point |
| `internal/markers` | parser for `<!-- name -->` marker blocks |
| `internal/jsonedit`, `internal/yamledit`, `internal/fsutil` | minimal JSON splicing, YAML node editing, file helpers (`WriteFileAtomic` refuses a symlink, `WriteFileKeepLink` is for the user's own config), path comparison (`Canonical`, `SamePath`, `EqualPath`, `Within`: on Windows from `GetFinalPathNameByHandle`, so junctions, 8.3 names and case are resolved; elsewhere `EvalSymlinks`), and private directory creation (`MkdirPrivate`: 0700, or a protected access list on Windows) |
| `internal/fakega` | test double: a fake `gentle-ai` implemented by the test binary itself (works on Windows) |

## Driver contract

A driver (`agents.Driver`) states the static facts about one agent:

| Fact | Meaning |
| --- | --- |
| `ID`, `DefaultRoot(home)`, `ConfigRootRel()` | identity and default location |
| `InstructionFile()`, `InstructionAlias()` | file that carries gentle-ai's marker blocks (`CLAUDE.md`, `AGENTS.md`) and an optional legacy config key for it |
| `StockRoot(home, getenv)` | where stock gentle-ai resolves its root for a given environment; used to prove isolation |
| `Isolate(profile, tempHome)` | environment overrides and links that make a temporary home resolve to the profile root; returns a `Layout` (`Env`, `Skip`, `Watch`) |
| `EnvDrop()` | variables removed from every stock run, default profiles included |
| `Targets(profile)` | files and directories the run is expected to change (backed up, restored, scanned) |
| `Outside(profile)` | seed and merge rule for state gentle-ai keeps outside the root (Claude's `.claude.json`) |
| `Allowlist(goos)` | agent-specific entries for the outside-root classification |
| `RootNoise()` | top-level names in the root that are tool noise, not gentle-ai output |
| `GlobalKeys()`, `ParseRules(...)` | agent-owned config keys and compilation of the profile's post-rules (`agents.Rules`) |

`agents.Rules` has `Before`, `After`, `Verify`, `Drift`, `PlanAccept`, `Targets`, `Allowed` and `NeedsInstruction`. Agents with no private rules return `agents.NoRules{}`.

## Drivers

| | Claude Code | Codex | OpenCode |
| --- | --- | --- | --- |
| `agent` value | `claude-code` (default when omitted) | `codex` | `opencode` |
| Default root | `~/.claude` | `~/.codex` | `~/.config/opencode` |
| Instruction file | `CLAUDE.md` (config key `instruction_file`, alias `claude_md`) | `AGENTS.md` | `AGENTS.md` |
| Extra-profile isolation | temp `HOME` with `.claude` linked to the root | `CODEX_HOME=<canonical root>` | root basename `opencode`: `XDG_CONFIG_HOME=<canonical parent>`; otherwise a temp `.config/opencode` link and `XDG_CONFIG_HOME=<temp>/.config` |
| Variables dropped from every run | `CLAUDE_CONFIG_DIR` | `CODEX_HOME` | `XDG_CONFIG_HOME`, `OPENCODE_CONFIG_DIR` |
| Outside-root state | `.claude.json`: only `mcpServers` merged into `<root>/.claude.json`; any other changed key is an error | none | none |
| Own allowlist entries | the root link, `.claude.json` | none | `.gentle-ai/bin/opencode` (launcher, discarded); `.local/share/opencode/log/**` (log of gentle-ai's `opencode --version` probe, discarded; the rest of `.local/share/opencode` holds credentials and stays Unknown) |
| Root noise | none | `tmp/` (Codex's `arg0-*` helper directories) | none |
| Private rules | `output_style`, `native_review`, `drop_mcp_duplicated_by_plugins`, `mcp_plugin_map` | none | none |

Notes from running stock gentle-ai 5.1.0:

* Codex writes absolute paths of the root into `config.toml`; with `CODEX_HOME` set to the canonical root they point at the real root.
* OpenCode resolves `XDG_CONFIG_HOME` only when it is absolute and `HOME` is the user home, so the temporary home and the XDG variable are always set together.
* In the OpenCode "direct" layout the XDG parent is the real directory containing the root, so tool noise (for example Go telemetry on Linux) could land next to the profile. The engine snapshots that directory and reports `notice: new entries next to the profile root ...`. Prefer a root whose basename is not `opencode` when the parent is shared.

## Isolation by platform

| | macOS, Linux | Windows |
| --- | --- | --- |
| Home variables of the temporary home | `HOME`, `TMPDIR`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` | `HOME`, `USERPROFILE`, `HOMEDRIVE`/`HOMEPATH`, `APPDATA`, `LOCALAPPDATA`, `TEMP`, `TMP` |
| Directory link | symlink | junction (no administrator rights needed); gentle-ai runs with `GODEBUG=winsymlink=0` so that it still sees the junction as a link (a Go compatibility setting, merged with the user's `GODEBUG`) |
| Path comparison | `EvalSymlinks` | final path of an open handle (junctions, 8.3 names and case resolved; `\\?\` prefix removed); default-root comparison ignores case |
| Directories created for secrets | mode 0700; an existing state directory with group or other permission bits, or owned by another user, is reported (`warning:` line), not changed | protected access list (current user, SYSTEM, Administrators); an existing state directory readable by others is reported, not changed |
| Run lock | `flock` | `LockFileEx` on one byte at a far offset (the holder's pid stays readable) |
| `GENTLE_AI_HOME` | persistent per profile, canonical path | same |

Each extra profile has a persistent `GENTLE_AI_HOME` under the state directory, seeded once from the real `~/.gentle-ai/state.json`. Home and `GENTLE_AI_HOME` are passed with symlinks resolved, because gentle-ai's lock files fail behind symlinked directories.

## Safety model

1. **Proof before run.** `StockRoot` computed from the exact environment of the run must equal the profile root.
2. **Allowlist after run.** Everything left in the temporary home is `Skip` (the link), `Merge` (agent-owned state), `Discard` (known global noise) or `Unknown`. `Unknown` fails the profile and names the path. The union is the driver entries, the link `Skip` entries, and `reconcile.SharedAllowlist(goos)` (gga config, tooling caches, Go telemetry; the Windows entries are `AppData/Roaming/gga/**` and `bin/gga.ps1`, observed with gentle-ai 5.3.0).
3. **Leak scan.** Every file the run changed in the root, `config.toml` included, must not contain the temporary home path (spelled as created, resolved, and with escaped, doubled or forward-slash backslashes; case-folded on Windows). The same scan reads, without following any link and within the linked-content limits (20000 files, 256 MiB), the files below each link whose linked content changed during the run, and the new top-level entries of the root that the backup does not cover (agent noise excluded). A leak there fails the profile; the message says that linked content is not rolled back (this tool never writes through a link) and where the pre-run copy is, and that new top-level entries are not in the backup. A limit or an unreadable file is reported as `INCOMPLETE` in the leak scan line.
4. **Backup and rollback.** Targets are copied with SHA-256 before the run; any failure restores them and removes files created in backed-up directories. A run that changes nothing, managed files and linked content alike, deletes its own backup. `restore` does not trust the manifest: before any write it requires generated blob names (`^[0-9]{4,}$`), absolute clean paths, a real parent directory (symlinks resolved) inside the allowed roots, and a known kind, and it masks modes to permission bits. The allowed roots are resolved once, before the first write, and a link the restore creates never widens them; every path is checked again right before it is touched. A link entry at the profile root is refused whole; a link entry with an allowed path below it (compared by spelling, ignoring case, and by file identity, `sameOrBelow`) is created only when it is already on disk with the recorded kind and target. Failures on single entries are collected into an `IncompleteError` (exit 1) and do not stop the other entries; the `restore` command never prunes, and the backup is never removed. The complete rules, with the reports and the partial-failure messages, are on the documentation page [Backups and restore](https://diegoazh.github.io/kunshi/backups-and-restore) (source: `docs/backups-and-restore.md`). Backups may contain tokens. They are pruned per profile (`backups.auto_prune`, default on; `backups.keep`, default 10, an integer >= 1) after a sync that ends `ok` (never after a failure, a rollback or `needs_review`) and by `kunshi backup prune`; the backup named by the profile's last-sync record is never deleted, and a backup of a run that did not finish is never deleted by the automatic pruning and does not count against `keep` (a sync or an `accept` writes the file `unfinished` into its backup right after creating it, before gentle-ai runs or anything changes, and removes it when it ended `ok` or `needs_review`, or failed with a completed rollback or restore; a killed run or a failed or interrupted rollback leaves it; `Load`, `Verify` and `Restore` ignore it; `kunshi backup prune` lists such a backup with the label `(from a run that did not finish)` and applies the normal keep rule to it, and `status` names it with the command to restore it, without changing the exit code), and a backup is deleted only when it is a real directory with a backup-ID name directly under `<state>/backups/<profile>/`, through an `os.Root` handle that never follows a link or junction. `sync` (not `--dry-run`) and `backup prune` first add the default `backups` block to profiles that lack it, under the run lock, with the in-place YAML edit; `init`, `profile add` and `profile discover` write it for new profiles.
5. **No silent drops.** Instruction-file blocks and upstream headings that no rule covers are held out of the file, reported, and make the run end `needs_review` (exit 2) until `accept` records the decision.
6. **One run at a time.** An advisory lock in the state directory; the kernel releases it on exit, so it is never stale. The lock file is never opened through a symlink. `KUNSHI_STATE_DIR` and `XDG_STATE_HOME` must be absolute.
7. **Real home untouched** for extra profiles; default profiles write exactly what gentle-ai writes when run by hand. This holds for what gentle-ai writes in the profile; gentle-ai's own probes (for example `opencode --version`) can still write logs and caches in the real HOME for a default profile, also under `--dry-run`; Go telemetry files (`go/telemetry`) were also seen there and next to an OpenCode direct-layout root (reported by the independent Linux and Windows checks, cause not pinned down).
8. **Interruption and leftovers.** SIGINT, SIGTERM and SIGHUP cancel the run (SIGHUP only when the process did not inherit it as ignored: a sync started with `nohup` survives its terminal), which rolls back and removes the temporary HOME; profiles that had not started are not run (status `skipped`: no backup, no temporary HOME, no gentle-ai home, last-sync record untouched) and the exit code stays 1. A killed run (SIGKILL, power loss) leaves its temporary HOME, which holds a copy of the profile's state file; each temporary HOME carries a marker file naming the state directory that owns it, and the next locked `sync` removes only real directories (not links) with our prefix, directly under the temp directory, owned by the current user and marked with the same state directory. The removal never walks by path: the directory must be a real directory (a link or reparse point given as the directory itself is refused), it is opened once as a handle that is checked to be the directory that was inspected, and each entry is removed relative to that handle, which unlinks links instead of entering them, so a link into a profile root is never followed, including one swapped in while the removal runs. `--dry-run` homes are swept only when older than one hour (a dry run holds no lock). A failed removal is a `warning:` line naming the path. Removal is ordered so that a partial failure stays claimable: every entry except the owner marker is removed first (an error on one does not stop the others), and the owner marker and the directory last, so a directory that could not be emptied still carries its marker and the next sweep finishes it (a plain `RemoveAll` may delete the marker first; observed on Windows). A kill between creating the directory and writing the marker leaves an empty directory: nothing is written into it before the marker, so it holds nothing to protect, and it is not claimed by any sweep (an unmarked directory is not ours to delete).
9. **Run record.** `last-sync/<profile>.json` is written as `in_progress` before a profile changes and as `failed` (with the first lines of the error) on failure. `status` reports both, plus `needs_review`, as "needs attention" (exit 2). The record cannot tell a live run from an interrupted one; it never stores more than the error text. A sync that finds an `in_progress` record of its profile (an interrupted sync) says so in that profile's report and names the backup the record held, or says that none was recorded, because its own record replaces it; a record that cannot be written is a `warning:` line in the profile's result, not a failure. If a process started by gentle-ai still holds its output after gentle-ai exited (reported by `internal/gaexec` as a typed `Lingering` result, not by searching the text), the report says that it was still running and may still write to the profile; the process is not stopped, the sync does not fail, and the backup is kept even when nothing looks changed. Hints about linked managed files are given for a failed run, never for a cancelled one. A linked instruction file whose target is missing is read as empty, and the report says so; any other read error is an error, as for a regular file.
10. **Symlinks inside a profile.** A symlink among the managed files or directories never aborts a sync and is never replaced by a regular file by this tool (`WriteFileAtomic` refuses it; post-rules skip the file and report it; only `accept` edits the user's own `config.yaml` through a link). Stock gentle-ai 5.3.0 itself refuses to read a linked instruction file or `settings.json` (`refusing to read symlink`, observed on macOS) and fails the run; the failure report then names every linked managed file in the root and says the link may be the cause. The backup records the link as an entry and also copies the linked content (files 0600, directories 0700, at most 20000 files and 256 MiB per link) under `linked/<n>/` **for manual recovery only**, with a content digest. The content may be shared with another profile or a dotfiles repository and gentle-ai may write through the link, so it is never restored automatically. Links inside linked content are recorded and not followed; sockets, FIFOs and devices are listed and never read; broken, looping or unreadable links are listed as not backed up. One unreadable directory, or one file that vanishes during the walk, is skipped and listed with its reason (the record becomes `partial`) and the walk goes on; this tool's own state directory, recognised by identity and not by how its path is spelled, is never entered (a link to one of its ancestors lists it as skipped, a link into it is not copied), so the copy cannot walk into its own output. The copy and the later comparison write the digest with the same code, so a skipped item is written the same way by both and untouched content is not reported as changed. A `partial` record is never reported as unchanged: what was not read cannot be compared, so the report says the content could only be partly read (`whether it changed is not known; no copy kept`) and the leak scan reads every readable file of it with an `INCOMPLETE` note. Such a link does not keep a backup by itself: when everything that was compared is unchanged the sync drops its backup like any other, since the part that was not read is not in the copy anyway. Rollback and `restore` leave a link with the same target alone, put a replaced link back (a regular file or an empty directory in its place is replaced, the file is gone like any file changed since the backup), and never delete a non-empty directory that took its place (a directory that cannot be removed for another reason is an error of the restore, not a note). An unchanged sync keeps its backup when the linked digest changed. On Windows a junction among the managed paths is a link in the same sense: it is told from other reparse points by its reparse tag (`IO_REPARSE_TAG_MOUNT_POINT`, or the symlink tag), recorded with kind `junction` in the entry and in the link record (older manifests omit the kind and mean a symlink; any other kind is rejected on load), copied and digested like a symlink, and put back through `internal/link` when it was replaced, because creating a symlink needs a privilege there. A manifest with a junction is not restorable on another OS. A profile root that is a symlink, or on Windows a junction, is refused ("configure the real directory"); the junction this tool creates in its own temporary HOME is not a profile root.

## Terminal output

Everything the command line prints (reports, `status`, errors, usage) goes through one writer (`internal/safetext`). File names, link targets, gentle-ai output and error text are external: they can carry ESC, OSC, CR or other control characters that a terminal acts on. The writer replaces C0 and C1 controls (ESC, BEL, CR, NUL, DEL, U+0085, U+009B, ...), Unicode bidirectional controls (U+202A to U+202E, U+2066 to U+2069, marks U+061C, U+200E and U+200F), U+2028 and U+2029, and bytes that are not valid UTF-8 by a visible escape (`\x1b`, `\u202e`, `\xff`). Line feeds and tabs are kept. Other text, including non-ASCII paths and Windows backslashes, prints unchanged. Records on disk (manifests, `last-sync`) keep the original text.

## Configuration reference

File: `~/.config/kunshi/config.yaml` (override with `--config`). Unknown keys are an error.

| Key | Meaning |
| --- | --- |
| `gentle_ai` | absolute path of the stock binary. It is an executed program: every sync runs it with the user's rights |
| `mcp_plugin_map` | Claude Code only: MCP server to plugin id, used by the plugin-duplicate guard |
| `profiles[].name` | unique name |
| `profiles[].agent` | `claude-code` (default), `codex`, `opencode` |
| `profiles[].root` | config root of the installation |
| `profiles[].default` | at most one per agent; its root must be the agent's default root |
| `profiles[].backups.auto_prune` | default `true`: after a sync of the profile ends `ok`, delete its backups beyond the newest `keep` (the backup of the last sync is always kept); `false` turns it off |
| `profiles[].backups.keep` | default `10`: an integer >= 1, else a config error naming the profile |
| `post_rules.instruction_file` | `keep_blocks`, `drop_blocks`, optional `first_block` (default: the first `keep_blocks` entry), `accepted_text`; every marker block must be in exactly one list. `claude_md` is a Claude Code-only alias |
| `post_rules.rewrite_config_root_paths` | extra profiles of every agent, default on: inside `gentle-ai:*` blocks, the agent's default config path (`~/.claude/`, `~/.codex/`, ...) becomes the profile root |
| `post_rules.output_style` | Claude Code only: `outputStyle` in `settings.json` |
| `post_rules.native_review` | Claude Code only: regenerate a local review-rules file from the upstream orchestrator block with a template |
| `post_rules.drop_mcp_duplicated_by_plugins` | Claude Code only |

Setting a Claude-only key on another agent is a validation error.

## Adding an agent

1. Create `internal/agents/<name>/` with a type implementing `agents.Driver`. Return `agents.NoRules{}` from `ParseRules` (calling `agents.RejectUnknown` on the profile's post-rule keys) unless the agent has private rules. Put OS-specific code in `_unix.go` / `_windows.go` files inside that package and fixtures in its own `testdata/`.
2. Add one line to `internal/agents/all/all.go`: `agents.Register(<name>.New())`.
3. Add driver tests: `StockRoot`, `Isolate`, `Targets`, allowlist classification, rule rejection. The engine, config, CLI, backup, reconcile, leak scan and postrules need no change; a test in `internal/agents/all` fails if agent-specific strings appear outside agent packages.
4. Extend the env-gated integration test with the new agent.

## Limitations and platform status

* **macOS**: independent runs of 2026-12-16 (arm64): the unit suite, also with `-race`; the integration tests against gentle-ai 5.3.0; end to end with the built binary. Earlier revisions were also run against gentle-ai 5.1.0.
* **Linux**: independent runs of 2026-12-16 in a Debian 13 arm64 container (Go 1.26.1, non-root): the unit suite with umask 022, 027 and 077 and with `-race`; the integration tests against gentle-ai 5.3.0 and 5.1.0, with OpenCode 2.5.1; end to end with seven profiles. amd64 was only run under emulation, on an earlier revision. Not run on a real machine or VM. CI (`.github/workflows/ci.yml`: `go vet` and `go test ./...` on Ubuntu, macOS and Windows) was added with the first public release and has no run history yet.
* **Windows**: independent runs of 2026-12-16 on Windows 11 **arm64** (a virtual machine, Go 1.26.1 `windows/arm64`, a standard account without administrator rights): the unit suite, where the tests that need a file symlink are skipped; the integration tests against real gentle-ai 5.3.0 and 5.1.0; end to end including hostile paths. No `-race`, no amd64 (cross-compiled only), no elevated account. gentle-ai has no Windows binaries upstream (source install with Go), so both versions were built from source.
  * Reparse points that are not links: told apart by tag and unit-tested on the tag mapping and on a file carrying the WSL FIFO tag (accepted by the file system, not a link). Not testable here: cloud-storage placeholders (no provider installed) and deduplication (a server feature).
  * Not exercised on Windows: file symlinks (the account lacks the privilege, so those tests skip with the reason; junctions stand in for directory links), the elevated-Administrators case of the owner check beyond its unit decision table (no elevation was available), and a real second user account for the access-list warning (an open parent directory is simulated with `icacls`).
  * A temporary HOME can stay busy for a few seconds after a run (observed now and then with gentle-ai 5.3.0; the holder was not identified). Removal retries for about six seconds, then reports a warning and leaves it for the next locked `sync`. If something keeps the temporary HOME directory itself busy through every retry, an empty directory without the owner marker can remain: it holds no data and no later `sync` claims it.
  * Branch coverage of the changed code was measured with `gobco` run inside the VM on a copy of the tree with the files the OS ignores removed (gobco type-checks every file of a package whatever its build constraints, and crashes on `*_unix.go` / `*_windows.go` pairs otherwise).
* Another process of the same user that changes a profile while a sync or a restore runs is not defended against; this tool assumes the profile is not being modified by anyone else then. Two parts are hardened: pruning of files created by a failed run (and of the empty directories they leave) and the removal of a temporary HOME work through directory handles and never follow a directory that was swapped for a link, so they delete nothing outside the directory being cleaned (tested on unix by swapping a directory while it is cleaned; those tests do not run on Windows, where an open directory cannot be renamed). The restore of the files of a backup (writes, and the removal of entries recorded as absent) still goes by path and is not covered by that.
* `--dry-run` writes no backup, state or profile file, but gentle-ai's own probes may write logs and caches in the real HOME. A never-synced profile has no instruction file, so its dry run fails reading it (the profile must be synced once first).
* Rollback restores whole files; a running agent that writes the same file between backup and rollback loses that write. Avoid syncing during active sessions.
* Line coverage is measured with `go test -cover`; branch coverage only for changed code, with `gobco` (see above), not as a standing gate.
