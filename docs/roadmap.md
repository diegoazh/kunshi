# Roadmap

kunshi, a companion for Gentle AI™, is pre-1.0. These are plans, not promises, and their order is not fixed.

- **Prune old backups.** Backups are never removed automatically today; a way to remove old ones safely is planned.
- **Clearer messages when gentle-ai output only reorders settings.** A run that only reorders keys should say so plainly.
- **Reject overlapping profile roots.** Two profiles whose roots contain one another should be refused at config load.
- **Dry run of a never-synced extra profile.** It reports `FAILED` today because the instruction file does not exist yet; it should explain or handle that case.
- **A second Ctrl+C while waiting.** Behavior of a second interrupt while a cancelled run is still waiting for gentle-ai to stop.
- **More agents.** Adding an agent means one driver package behind the driver interface; see [SPEC.md](https://github.com/diegoazh/kunshi/blob/HEAD/SPEC.md).

Beyond these: Windows amd64 and Linux amd64 runs on real hardware, and results with newer gentle-ai releases.
