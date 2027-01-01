<!-- Gentle Hub listing icon: <img src="docs/public/brand/icon-256.png" alt="kunshi"> -->
<h1 align="center">
  <img src="docs/public/brand/logo-light.svg#gh-light-mode-only" alt="kunshi" width="320">
  <img src="docs/public/brand/logo-dark.svg#gh-dark-mode-only" alt="kunshi" width="320">
</h1>

**Run gentle-ai in every profile.**

Do you have a personal and a work Claude Code on the same machine? [Gentle AI™](https://github.com/Gentleman-Programming/gentle-ai) sets up one of them. kunshi keeps them all up to date with one command:

```sh
kunshi sync
```

- **One command for every install**, instead of repeating the setup by hand.
- **Each one keeps its own rules**, such as a different output style for work.
- **A backup before every change.** If an update fails, that install goes back to how it was.

When an update changes something you may care about, `sync` ends with one line such as `3 things to review: kunshi review`. Run that and answer yes or no with the arrow keys; you do not edit any file.

Works with Claude Code, Codex and OpenCode. If you have only one install of each, you don't need it.

> **Independent community tool.** kunshi is not affiliated with, endorsed by, or supported by Gentle AI or its maintainers. Gentle AI™ is a trademark of Alan Buscaglia.
>
> **Status: new, pre-1.0.** The command line, config keys and backup format may still change. See [Testing](#how-it-was-tested) for what has and has not been run.

Documentation: <https://diegoazh.github.io/kunshi/>

## Why this exists

Gentle AI configures the installation of each agent of the current user. If you keep several installations of the same agent, such as a personal and a work profile, kunshi runs the unmodified `gentle-ai` CLI once for each of them, from the outside, and changes nothing in Gentle AI itself.

## Who it is for

People who use gentle-ai and keep more than one installation of the same agent, for example a personal and a work Claude Code (`~/.claude` and `~/.claude-work`).

## What it does

- Runs `gentle-ai sync --agent <agent>` for each configured profile.
- Isolates every non-default profile under a temporary `HOME`, and checks before each run that gentle-ai will resolve that profile's root.
- Applies per-profile post-sync rules: instruction-file block filter, root-path rewrite and, for Claude Code, output style, local review rules and an MCP duplicate guard.
- Backs up first, rolls a failed profile back automatically, and offers `restore`.
- Never stops to ask during a sync. What there is to decide waits for `review`, which asks one question at a time; answering is optional.

## What it does not do

- It is not a fork of gentle-ai and never modifies, patches or reimplements it.
- It does not install or update gentle-ai.
- It makes no network connections of its own and does not publish or sync anything to any cloud.
- Restore never writes through a link to anywhere outside the profile's configured paths (the one exception is a profile root that is itself a link, which it follows so a backup can still be put back).
- Prunes old backups: automatically after a successful sync (on by default, the newest 10 per profile), or by hand with `backup prune`.

## Requirements

- A stock gentle-ai binary you trust (it is executed on every sync). Integration-tested with 5.1.0 and 5.3.0; the latest upstream release, v5.3.1, is untested.
- Go 1.26.1 or newer, to install or build.
- macOS, Linux or Windows. On Windows, build `gentle-ai.exe` from source: upstream publishes no Windows binaries.
- For OpenCode profiles, the `opencode` CLI on `PATH`.

## Install

Homebrew (macOS, Linux):

```sh
brew install diegoazh/tap/kunshi
```

Scoop (Windows):

```sh
scoop bucket add diegoazh https://github.com/diegoazh/scoop-bucket
scoop install kunshi
```

Debian, Ubuntu (`.deb`) and Fedora, RHEL, openSUSE (`.rpm`): download the package for your architecture from [GitHub Releases](https://github.com/diegoazh/kunshi/releases), then:

```sh
sudo dpkg -i kunshi_<version>_linux_<arch>.deb
sudo rpm -i kunshi_<version>_linux_<arch>.rpm
```

Other systems: download the `.tar.gz` or `.zip` archive from Releases (each release lists a `checksums.txt`).

With Go:

```sh
go install github.com/diegoazh/kunshi/cmd/kunshi@latest
```

Or build from source:

```sh
git clone https://github.com/diegoazh/kunshi.git
cd kunshi
go build -trimpath -o ~/.local/bin/kunshi ./cmd/kunshi
```

## Quick start

```sh
kunshi init            # create the config; asks before adding each install it finds
kunshi sync --dry-run  # preview what a sync would change
kunshi sync            # update every profile
kunshi review          # answer what the last sync left to decide, if anything
kunshi status          # last sync, drift, backups
```

`kunshi init` finds `gentle-ai` in your `PATH` (or takes `--gentle-ai PATH`), looks for installs such as `~/.claude`, `~/.claude-work`, `~/.codex*` and `~/.config/opencode*`, and asks before adding each one. It never overwrites an existing config. Later, `kunshi profile discover` offers the installs you have not added yet.

Prefer to write the config yourself? Save this as `~/.config/kunshi/config.yaml` (or pass `--config PATH`):

```yaml
gentle_ai: /usr/local/bin/gentle-ai
profiles:
  - {name: claude-main, root: ~/.claude, default: true}
  - {name: claude-work, root: ~/.claude-work}
  - {name: codex-work, agent: codex, root: ~/.codex-work}
  - {name: oc-work, agent: opencode, root: ~/.config/opencode-work}
```

`gentle_ai` is an executed program: point it only at a binary you trust and keep the config file writable by you alone. `kunshi init` creates the file private to your user.

## Configuration

Unknown keys are an error. Ready-to-copy files are in [`examples/`](examples/): `minimal.yaml`, `multi-agent.yaml`, and `config.yaml` (every Claude Code key, commented). Key reference: [Configuration](https://diegoazh.github.io/kunshi/configuration).

## Commands

| Command | What it does |
| --- | --- |
| `init [--gentle-ai PATH] [--yes] [--config PATH]` | Create the config: find gentle-ai and your installs, ask before adding each. Never overwrites. |
| `profile discover [--yes] [--config PATH]` | Find installs not configured yet and offer to add them. |
| `profile add NAME --root PATH [--agent AGENT] [--default] [--config PATH]` | Add one profile by hand. |
| `profile list [--config PATH]` | Show the configured profiles. |
| `profile remove NAME [--config PATH]` | Take a profile out of the config. Its folder, the state directory and backups are not touched. |
| `profile rename OLD NEW [--config PATH]` | Rename a profile and carry its history: backups, last sync and the other records kept under its name. |
| `sync [--profile NAME ...] [--dry-run] [--verbose] [--config PATH]` | Run gentle-ai for each profile, then its post-rules. One line per profile; `--verbose` shows every step, `--dry-run` previews. |
| `review [--profile NAME ...] [--config PATH]` | Answer what a sync left to decide, one question at a time: arrow keys and Enter, `q` to quit. Applied together at the end, after a backup. |
| `status [--profile NAME ...] [--config PATH]` | Last sync, post-rule drift and available backups. Never writes. |
| `restore --profile NAME --backup ID [--config PATH]` | Put back the files of a backup, hashes verified first. |
| `backup prune [--profile NAME ...] [--keep N] [--dry-run] [--yes] [--config PATH]` | Delete old backups: prints what it keeps and deletes, then asks once. `--keep N` overrides the config for this run. |
| `accept --profile NAME [--config PATH]` | Record everything as seen and keep your own text, without questions. Optional. |
| `version` | Print `kunshi <version>`. Needs no config. |
| `help` | Usage. Add `-h` to a command to list its options. |

Exit codes: `0` ok (notices included), `1` error (a failed profile is restored from its backup), `2` `status` found drift or a last sync that needs attention. Details: [Commands](https://diegoazh.github.io/kunshi/commands).

## Backups and restore

Before a sync that may change a profile, the files the agent's driver lists are copied to `<state dir>/backups/<profile>/<UTC timestamp>/` with a SHA-256 manifest. A sync that changes nothing deletes its own backup. **Backups may contain tokens**: keep the state directory private.

Old backups are pruned. After a sync that ends `ok`, kunshi keeps the newest `keep` backups of that profile (10 by default) and deletes the rest; the backup recorded by the last sync is always kept. Auto-pruning is on by default. Each profile has its own settings, which kunshi writes into the config for you:

```yaml
profiles:
  - name: personal
    root: ~/.claude
    backups:
      auto_prune: true   # false turns automatic pruning off for this profile
      keep: 10           # integer >= 1
```

Nothing is pruned after a failed sync. `kunshi backup prune` does it by hand for every profile or the ones named with `--profile`, and shows what it would delete first.

```sh
kunshi status --profile NAME
kunshi restore --profile NAME --backup ID
```

The state directory is `$KUNSHI_STATE_DIR`, else `$XDG_STATE_HOME/kunshi`, else `~/.local/state/kunshi`. The manifest is not trusted, and restore writes only inside the profile's configured paths. Full rules: [Backups and restore](https://diegoazh.github.io/kunshi/backups-and-restore).

## Uninstall

1. Optional: `kunshi restore --profile NAME --backup ID` for any profile you want back as it was before a sync (do it before step 3).
2. Delete the binary (`$(go env GOPATH)/bin/kunshi`, or where you built it).
3. Delete the config directory `~/.config/kunshi/` and the state directory (above). The state directory holds the backups and per-profile gentle-ai homes; it is safe to delete once you no longer need them.

Your profile roots and gentle-ai are not touched; they keep the content of the last sync. More: [Install and uninstall](https://diegoazh.github.io/kunshi/install).

## How it was tested

A Go suite of about 540 test functions in 101 files across 23 packages, with a fake gentle-ai, plus opt-in integration tests against the real binary.

- Full suite run on macOS (arm64), Linux arm64 (container, non-root) and Windows 11 arm64 (VM). Integration tests passed against gentle-ai 5.1.0 and 5.3.0.
- A randomized restore safety test runs 400 generated sequences per suite run; extended runs of tens of thousands of sequences on macOS and Linux and thousands on Windows found no escape outside the profile root.
- Changed code in the last hardening round met at least 85% line and 85% branch coverage.
- The author uses it daily with two Claude Code profiles.
- **Not yet run:** Windows amd64, Linux amd64 on real hardware, file symlinks on Windows without privilege (tests skip), cancel-by-signal on Windows. CI (`go vet` and `go test ./...` on Ubuntu, macOS and Windows) was added with the first public release.

Details: [Testing](https://diegoazh.github.io/kunshi/testing).

## Project status

New and pre-1.0; expect changes. Planned work is on the [Roadmap](https://diegoazh.github.io/kunshi/roadmap). Design and package map: [SPEC.md](SPEC.md).

## Security

See [SECURITY.md](SECURITY.md) to report a vulnerability privately.

## License

[MIT](LICENSE).
