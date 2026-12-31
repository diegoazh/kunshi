# FAQ and troubleshooting

## What is "To review (optional)"?

Things a sync accepted and you may want to look at: a new instruction-file block, new text, a new upstream heading, a new folder. The profile is `ok` and nothing is required of you. Run `kunshi accept --profile NAME` to stop the notices about blocks, text and headings. To remove a block instead, add it to `drop_blocks` and sync again. `status` exits 2 only for drift or a last sync that failed or never finished.

## My dry run says `FAILED: CLAUDE.md: ... no such file`

A profile that was never synced has no instruction file yet. Run `kunshi sync` once, then dry-run. (This is on the [Roadmap](/roadmap).)

## Does `--dry-run` write nothing?

It takes no backup and writes no state and no profile file of its own. Gentle AI™ still runs its probes (for example `opencode --version`), which can leave logs and caches in your real home for a default profile. Go telemetry files (`go/telemetry`) have also been seen, in the real home and next to an OpenCode profile in the direct layout.

A `--dry-run` also uses a temporary home, which can be left behind if the run is killed. It holds no lock, so a later non-dry-run `sync` removes such a leftover only once it is more than one hour old.

## A profile failed with `refusing to read symlink`

Stock gentle-ai 5.3.0 refuses to read a symlinked instruction file or Claude Code `settings.json`. The profile was rolled back and the link left alone. Replace the link with a regular file (copy the linked content over it) and sync again. See [Backups and restore](/backups-and-restore).

## `status` says the last sync "never finished"

A sync records itself as in progress before a profile changes, so a kill or power cut leaves that record. It cannot tell an interrupted sync from one still running: check for a running process before restoring.

## A second run says another run holds the lock

`sync`, `restore` and `accept` run one at a time. The message names the holder's pid. The lock is released by the kernel on exit, so a leftover `run.lock` file is never stale.

## A temporary home is still there on Windows

Windows cannot delete what a process still holds. Removal retries for about six seconds, then the report says so and the next `sync` removes it.

## The state directory warning

`sync` prints `warning:` when other accounts could read an existing state directory. It does not change it. Restrict it yourself, because backups may hold tokens.

## Can I use it with a gentle-ai version other than 5.1.0 or 5.3.0?

Those two were tested. It may work with others, since the tool runs the stock binary, but nothing else has been checked, including the latest release v5.3.1.

## Is this official?

No. kunshi is an independent community tool. It is not affiliated with, endorsed by, or supported by Gentle AI or its maintainers. Gentle AI™ is a trademark of Alan Buscaglia.

## Where do I report a bug or a vulnerability?

Bugs: the GitHub issues of this repository. Vulnerabilities: see [Security](/security).
