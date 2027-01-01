# FAQ and troubleshooting

## What does "3 things to review: kunshi review" mean?

The update worked, and it changed or added something you may want a say in. Run `kunshi review` and answer each question with the arrow keys and Enter. You do not have to edit any file, and you can ignore it: your profiles keep working.

## I answered "No". Will it ask again?

Not for the same change. If gentle-ai changes that text, file or folder again, you are asked again.

## Can I undo my answers?

`review` takes a backup before it applies anything and prints its ID. `kunshi restore --profile NAME --backup ID` puts the files back, including your review-rules template. It does not undo what was recorded in your config file, so you are not asked again. To be asked again by hand:

- For a marked section, loose lines or a review-rules part you refused, delete the entry from `keep_blocks`, `drop_blocks`, `accepted_text` or `ignored_upstream_sections`, then run `kunshi sync`.
- For a part you had rewritten, put the previous `upstream_sha256` value back in its `adapted_sections` entry. Deleting the entry does not bring the same question back: kunshi stops tracking your text, and asks about the part as a new one, which it will not add next to yours. `review` does not keep the previous value for you, so copy your config file before answering if you may want this.

If several profiles share a review-rules template, restoring one profile's `review` backup also puts that shared template back for all of them.

## What is under "Notes"?

Messages with nothing to answer, such as a warning or a setting that was changed. The profile is `ok` and nothing is required of you. `status` exits 2 only for drift or a last sync that failed or never finished.

## My dry run says `FAILED: CLAUDE.md: ... no such file`

A profile that was never synced has no instruction file yet. Run `kunshi sync` once, then dry-run. (This is on the [Roadmap](/roadmap).)

## Does `--dry-run` write nothing?

It takes no backup and writes no state and no profile file of its own. Gentle AI™ still runs its probes (for example `opencode --version`), which can leave logs and caches in your real home for a default profile. Go telemetry files (`go/telemetry`) have also been seen, in the real home and next to an OpenCode profile in the direct layout.

A `--dry-run` also uses a temporary home, which can be left behind if the run is killed. It holds no lock, so a later non-dry-run `sync` removes such a leftover only once it is more than one hour old.

## A profile failed with `refusing to read symlink`

Stock gentle-ai 5.3.0 refuses to read a symlinked instruction file or Claude Code `settings.json`. The profile was rolled back and the link left alone. Replace the link with a regular file (copy the linked content over it) and sync again. See [Backups and restore](/backups-and-restore).

## `status` says the last sync "never finished"

A sync records itself as in progress before a profile changes, so a kill or power cut leaves that record. It cannot tell an interrupted sync from one still running: check for a running process before restoring.

## A command says kunshi is already running

`sync`, `review`, `restore` and `accept` run one at a time, and a `review` waiting for your answers counts: finish or quit it. The message names the pid of the running one. The lock is released by the kernel on exit, so a leftover `run.lock` file is never stale.

## A temporary home is still there on Windows

Windows cannot delete what a process still holds. Removal retries for about six seconds, then the report says so and the next `sync` removes it.

## The state directory warning

`sync` prints `warning:` when other accounts could read an existing state directory. It does not change it. Restrict it yourself, because backups may hold tokens.

## Can I use it with a gentle-ai version other than 5.1.0 or 5.3.0?

Those two were tested. It may work with others, since the tool runs the stock binary, but nothing else has been checked, including the latest release v5.3.1.

## Can I use it with an AI assistant?

Yes: give your assistant [llms.txt](https://diegoazh.github.io/kunshi/llms.txt), a short guide to kunshi with links to these pages.

## Is this official?

No. kunshi is an independent community tool. It is not affiliated with, endorsed by, or supported by Gentle AI or its maintainers. Gentle AI™ is a trademark of Alan Buscaglia.

## Where do I report a bug or a vulnerability?

Bugs: the GitHub issues of this repository. Vulnerabilities: see [Security](/security).
