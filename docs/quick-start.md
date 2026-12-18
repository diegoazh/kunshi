# Quick start

You need kunshi [installed](/install) and a Gentle AI™ (`gentle-ai`) binary.

## 1. Write a config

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

## 2. Sync each extra profile once, then dry-run

A profile that was never synced has no instruction file yet, so its dry run fails. Sync first, then preview:

```sh
kunshi sync
kunshi sync --dry-run
```

`--dry-run` passes gentle-ai's `--dry-run` and takes no backup. It is not a promise that nothing on the machine is written; see [FAQ](/faq).

## 3. Read the result

The report lists each profile and ends with a summary line. The exit code tells you what to do:

| Exit code | Meaning | Do |
| --- | --- | --- |
| 0 | ok | nothing |
| 1 | a profile failed (it was restored from its backup), or bad usage or config | read the message |
| 2 | something is undecided | read the report, then run `kunshi accept --profile NAME` |

## 4. Check state any time

```sh
kunshi status
```

It never writes and takes no lock.

## Next step

Tune the [configuration](/configuration), or read about [backups and restore](/backups-and-restore).
