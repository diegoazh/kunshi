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

Auto-pruning is on by default. The backup of the profile's last sync is always kept, and nothing is pruned after a failed or `needs_review` sync. `kunshi init`, `profile add` and `profile discover` write this block for every profile they create, and `sync` and `backup prune` add it to profiles that lack it (existing values are never rewritten). See [Backups and restore](/backups-and-restore#pruning-old-backups).

## Post-rules

| Key | Applies to | Meaning |
| --- | --- | --- |
| `post_rules.instruction_file` | all agents | `keep_blocks`, `drop_blocks`, optional `first_block` (default: the first `keep_blocks` entry) and `accepted_text`. Every marker block of the instruction file (`CLAUDE.md` or `AGENTS.md`) must be in exactly one list. `claude_md` is an alias for Claude Code profiles. |
| `post_rules.rewrite_config_root_paths` | extra profiles, all agents; on by default | Inside `gentle-ai:*` blocks, the agent's default config path (`~/.claude/`, `~/.codex/`, ...) becomes the profile root. |
| `post_rules.output_style` | Claude Code only | Value written to `outputStyle` in `settings.json`. |
| `post_rules.native_review` | Claude Code only | Regenerate a local review-rules file from the upstream orchestrator block with a template. |
| `post_rules.drop_mcp_duplicated_by_plugins` | Claude Code only | Remove MCP servers that an enabled plugin already provides (uses `mcp_plugin_map`). |

Setting a Claude-only key on another agent is a validation error.

## Nothing is dropped silently

Content the rules have not been told about is held out and reported, and the run ends with exit code 2 until you decide:

- **Instruction file.** A marker block in neither `keep_blocks` nor `drop_blocks` is held out of the file for that run (it stays in the backup). The file is still rewritten with the known lists, so your own blocks are never lost. New unmarked text that was not in the pre-sync file is held out the same way; text that was already there stays.
- **native_review.** Every heading of the upstream `source_block` must be imported by the template, listed in `adapted_sections`, or listed in `ignored_upstream_sections`. An unlisted heading, or an adapted section whose upstream text changed, keeps the previous review-rules file.

Read the report, then run `kunshi accept --profile NAME`. See [Commands](/commands#accept).

To **keep** an undecided block instead of dropping it, add it to `keep_blocks` by hand and sync again.

## Where state is stored

| Variable | Effect |
| --- | --- |
| `KUNSHI_STATE_DIR` | State directory (absolute path required). |
| `XDG_STATE_HOME` | Used as `$XDG_STATE_HOME/kunshi` when the first is unset (absolute path required). |
| neither | `~/.local/state/kunshi` (on Windows, under your user profile). |

A relative value is an error.
