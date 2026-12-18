# Introduction

**Run gentle-ai in every profile.**

kunshi runs the upstream [Gentle AI™](https://github.com/Gentleman-Programming/gentle-ai) CLI (`gentle-ai`, stock and unmodified) **once per local agent profile** (Claude Code, Codex and OpenCode), keeps extra profiles isolated from each other, applies your post-sync rules, and takes a backup before it changes anything so you can restore it.

::: warning Independent community tool
kunshi is an independent community tool. It is not affiliated with, endorsed by, or supported by Gentle AI or its maintainers. Gentle AI™ is a trademark of Alan Buscaglia.
:::

::: info Project status
New and pre-1.0. The command line, the config keys and the backup format may still change. Read the [Roadmap](/roadmap) and the [Testing](/testing) page for what has and has not been exercised.
:::

## Why this exists

Gentle AI configures the installation of each agent of the current user. If you keep several installations of the same agent, such as a personal and a work profile, kunshi runs the unmodified `gentle-ai` CLI once for each of them, from the outside, and changes nothing in Gentle AI itself.

## Who it is for

You use gentle-ai and keep **more than one installation of the same agent**, for example a personal and a work Claude Code (`~/.claude` and `~/.claude-work`). If you keep several installations of the same agent, kunshi runs gentle-ai for each of them with one command.

## What it does

- Runs `gentle-ai sync --agent <agent>` for each profile you configure, default profile first.
- Gives every non-default ("extra") profile a temporary `HOME` so gentle-ai resolves that profile's root as the agent's config directory, and checks that before it runs.
- Applies per-profile **post-rules** afterwards: an instruction-file block filter, a root-path rewrite, and, for Claude Code only, an output style, local review rules and an MCP duplicate guard.
- Backs up the files the run may change, restores the profile from that backup if the run fails, and offers `restore` for putting a backup back by hand.
- Reports anything it was not told about (new instruction blocks, new text) and ends with exit code 2 until you run `accept`.

## What it does not do

- It is **not a fork** of gentle-ai and does not modify, patch or reimplement it. Whatever Gentle AI adds in a later release reaches your profiles unchanged.
- It makes no network connections of its own and does not publish or sync anything to any cloud. (gentle-ai, which it runs, is a separate program with its own behavior.)
- It does not update gentle-ai for you: you install gentle-ai, point the config at the binary, and update it yourself.
- Restore never writes through a link to anywhere outside the profile's configured paths (the one exception is a profile root that is itself a link, which it follows so a backup can still be put back). See [Backups and restore](/backups-and-restore).
- It does not prune old backups yet (see the [Roadmap](/roadmap)).

## Compatibility

Integration tests were run against stock gentle-ai 5.1.0 and 5.3.0. The latest upstream release at the time of writing is v5.3.1, which has not been tested. See [Testing](/testing).

## Where to go next

| I want to... | Page |
| --- | --- |
| Install or remove it | [Install and uninstall](/install) |
| Get a first sync working | [Quick start](/quick-start) |
| Look up a config key | [Configuration](/configuration) |
| Look up a command or exit code | [Commands](/commands) |
| Undo a sync | [Backups and restore](/backups-and-restore) |
| Understand the isolation | [How it works](/how-it-works) |
| Report a problem | [Security](/security), [FAQ](/faq) |
