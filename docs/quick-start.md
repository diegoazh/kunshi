# Quick start

You need kunshi [installed](/install) and a Gentle AI™ (`gentle-ai`) binary.

## 1. Create the config

```sh
kunshi init
```

`init` finds `gentle-ai` in your `PATH` (or use `--gentle-ai PATH`), looks for installs such as `~/.claude`, `~/.claude-work`, `~/.codex*` and `~/.config/opencode*`, and asks before adding each one: `Add ~/.claude-work (claude-code) as claude-work? [Y/n]`, then the name to use (Enter keeps the proposal). `--yes` accepts everything it found. It never overwrites an existing config, and it creates the file private to your user. See [Commands](/commands#init).

Installed another agent or profile later? Run `kunshi profile discover`. To add one by hand: `kunshi profile add NAME --root PATH [--agent AGENT] [--default]`. `kunshi profile list` shows what is configured.

### Or write it by hand

Save this as `~/.config/kunshi/config.yaml` (or pass `--config PATH` to every command). Keep the entries for the agents you use.

```yaml
gentle_ai: /usr/local/bin/gentle-ai
profiles:
  # Claude Code (the default agent)
  - {name: claude-main, root: ~/.claude, default: true}
  - {name: claude-work, root: ~/.claude-work}
  # Codex
  - {name: codex-main, agent: codex, root: ~/.codex, default: true}
  - {name: codex-work, agent: codex, root: ~/.codex-work}
  # OpenCode
  - {name: oc-main, agent: opencode, root: ~/.config/opencode, default: true}
  - {name: oc-work, agent: opencode, root: ~/.config/opencode-work}
```

Each agent may have one `default: true` profile (the agent's default root, run with your real `HOME`). Every other profile is an extra and runs under a temporary `HOME`.

More examples in the repository: [minimal.yaml](https://github.com/diegoazh/kunshi/blob/HEAD/examples/minimal.yaml), [multi-agent.yaml](https://github.com/diegoazh/kunshi/blob/HEAD/examples/multi-agent.yaml) and [config.yaml](https://github.com/diegoazh/kunshi/blob/HEAD/examples/config.yaml) (every Claude Code key, commented).

::: warning
`gentle_ai` points at an executed program. Use only a binary you trust and keep the config file writable by you alone.
:::

## 2. Preview, then sync

```sh
kunshi sync --dry-run
kunshi sync
```

`--dry-run` passes gentle-ai's `--dry-run` and takes no backup. It is not a promise that nothing on the machine is written; see [FAQ](/faq). A profile that was never synced may have no instruction file yet, and its dry run then fails: run `kunshi sync` once, then preview again.

## 3. Read the result

The report has one line per profile, followed, when there is something to decide, by one line such as `3 things to review: kunshi review`. The exit code tells you what to do:

To answer, run `kunshi review`. It shows one change at a time, and you pick an answer with the arrow keys and Enter. Nothing changes until you answer the last one, and `q` quits without changing anything. You do not have to edit any file. See [Commands](/commands#review).

| Exit code | Meaning | Do |
| --- | --- | --- |
| 0 | ok | nothing; reviewing the list is optional |
| 1 | a profile failed (it was restored from its backup), or bad usage or config | read the message |
| 2 | `status` only: drift, or a last sync that failed or never finished | read what `status` says |

## 4. Check state any time

```sh
kunshi status
```

It never writes and takes no lock.

## Next step

Tune the [configuration](/configuration), or read about [backups and restore](/backups-and-restore).
