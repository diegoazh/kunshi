# Configuration

kunshi is configured with one YAML file that names your Gentle AI™ binary and your profiles.

File: `~/.config/kunshi/config.yaml`, or any path with `--config PATH`. A leading `~` is expanded. **Unknown keys are an error.** Annotated examples: [minimal.yaml](https://github.com/diegoazh/kunshi/blob/HEAD/examples/minimal.yaml), [multi-agent.yaml](https://github.com/diegoazh/kunshi/blob/HEAD/examples/multi-agent.yaml), [config.yaml](https://github.com/diegoazh/kunshi/blob/HEAD/examples/config.yaml), and the review template [native-review.md](https://github.com/diegoazh/kunshi/blob/HEAD/examples/templates/native-review.md).

You do not have to write it by hand: [`kunshi init`](/commands#init) creates it and [`kunshi profile add`, `discover`, `list` and `remove`](/commands#profile-discover) manage the profiles. They keep your comments and key order. The file `init` creates starts with a comment that points to this page and is private to your user.

## Top-level keys

| Key | Meaning |
| --- | --- |
| `gentle_ai` | Absolute path of the stock gentle-ai binary. **It is an executed program**: every sync runs it with your user's rights. Keep the config file writable by you alone. |
| `mcp_plugin_map` | Claude Code only. MCP server name to plugin id, used by the duplicate guard. |
| `profiles` | The list of profiles. It may be empty (`profiles: []`); `sync` and `status` then say there is nothing to run. |

## Profile keys

| Key | Meaning |
| --- | --- |
| `name` | Unique name. Used with `--profile`. The profile's history is kept under it, so change it with [`kunshi profile rename`](/commands#profile-rename), not by hand. |
| `agent` | `claude-code` (default when omitted), `codex` or `opencode`. |
| `root` | Config root of the installation, for example `~/.claude-work`. |
| `default` | At most one per agent. Its root must be the agent's default root (see below). A default profile runs with your real `HOME`. |
| `post_rules` | Optional rules applied after gentle-ai ran. |
| `backups` | Pruning of this profile's old backups; see below. kunshi writes it for you. |

`kunshi profile add` also refuses a root that another profile already uses. Roots under your home are written as `~/...`.

Default roots: Claude Code `~/.claude`, Codex `~/.codex`, OpenCode `~/.config/opencode`.

A profile root must be a real directory. A symlink (or, on Windows, a junction) is refused: configure the real directory.

## Backups settings

| Key | Default | Meaning |
| --- | --- | --- |
| `backups.auto_prune` | `true` | After a sync of this profile ends `ok`, delete its older backups beyond the newest `keep`. `false` turns it off. |
| `backups.keep` | `10` | How many of the newest backups to keep. An integer of at least 1; `0` or less is an error that names the profile. |

```yaml
profiles:
  - name: personal
    root: ~/.claude
    backups:
      auto_prune: true
      keep: 10
```

Auto-pruning is on by default. The backup of the profile's last sync is always kept, and nothing is pruned after a failed sync. `kunshi init`, `profile add` and `profile discover` write this block for every profile they create, and `sync` and `backup prune` add it to profiles that lack it (existing values are never rewritten). See [Backups and restore](/backups-and-restore#pruning-old-backups).

## Post-rules

| Key | Applies to | Meaning |
| --- | --- | --- |
| `post_rules.instruction_file` | all agents | `keep_blocks`, `drop_blocks`, optional `first_block` (default: the first `keep_blocks` entry) and `accepted_text`. Blocks of the instruction file (`CLAUDE.md` or `AGENTS.md`) in `drop_blocks` are removed; all others stay, and a block in neither list is named in a notice. A block cannot be in both lists. `claude_md` is an alias for Claude Code profiles. |
| `post_rules.rewrite_config_root_paths` | extra profiles, all agents; on by default | Inside `gentle-ai:*` blocks, the agent's default config path (`~/.claude/`, `~/.codex/`, ...) becomes the profile root. |
| `post_rules.output_style` | Claude Code only | Value written to `outputStyle` in `settings.json`. |
| `post_rules.native_review` | Claude Code only | Regenerate a local review-rules file from the upstream orchestrator block with a template. |
| `post_rules.drop_mcp_duplicated_by_plugins` | Claude Code only | Remove MCP servers that an enabled plugin already provides (uses `mcp_plugin_map`). |

Setting a Claude-only key on another agent is a validation error.

## What the rules do not mention

A sync only removes what you asked it to remove. Anything else stays, and can be decided with `kunshi review`:

- **Instruction file.** A marker block in neither `keep_blocks` nor `drop_blocks`, and new text outside any block, stay in the file. A profile without an `instruction_file` rule gets no such notices.
- **native_review.** Each heading the template imports is looked for in the `source_block` first, then in the Markdown files under `<root>/gentle-ai/`. When all are found and no forbidden phrase appears, the file is regenerated; otherwise your existing file is left exactly as it is and the notice says why. A change in the upstream text of an adapted section, or a new upstream heading, is a notice only.

None of this fails a sync. `kunshi review` asks about it one item at a time ([Commands](/commands#review)); `kunshi accept --profile NAME` records everything as seen ([Commands](/commands#accept)).

## New top-level entries

When a run creates a new file or folder at the top of a profile root, it is named in a notice. A file or folder there that the backups do not cover yet, new or not, is added to them only when gentle-ai itself lists a file in it among those it changed (the `  - <path>` lines under `Sync actions executed: N files changed`). It is then remembered in the state directory and backed up from the next sync on. An entry gentle-ai does not list, or output in another form, means the entry is named and left alone: never backed up, never deleted.

A remembered entry is checked again at every sync, with everything in it. It is left out of that backup, with a notice, while it holds any of these: a database or its side files (`.db`, `.sqlite`, `-wal`, `-shm`, `-journal`); credentials or secrets (`.env`, key and certificate files, `.netrc`, `.npmrc`, `.jks`, `id_*` private keys, or a name with a word such as `credentials`, `secret`, `token`, `auth`, `password` or `key`); a link or special file; a `.git`; more than 500 files or 10 MiB; or something that cannot be read. Folders the agent keeps its own state in (for Claude Code, for example `projects`, `sessions`, `plugins`, `cache`, `logs`) are never taken.

A rollback or restore only puts back the files the backup holds of a remembered entry. It never deletes anything there: newer files stay and are named. No restore writes or removes anything through a folder that became a link after the backup; those files are named as not restored.

## Where state is stored

| Variable | Effect |
| --- | --- |
| `KUNSHI_STATE_DIR` | State directory (absolute path required). |
| `XDG_STATE_HOME` | Used as `$XDG_STATE_HOME/kunshi` when the first is unset (absolute path required). |
| neither | `~/.local/state/kunshi` (on Windows, under your user profile). |

A relative value is an error.
