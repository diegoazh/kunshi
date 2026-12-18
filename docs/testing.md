# Testing

kunshi, which runs the Gentle AI™ CLI, is new, so this page says what was run and, as plainly, what was not.

## What the suite covers

A Go suite of about 540 test functions in 101 test files across all 23 packages. Areas covered:

- **Backup and restore**: manifest validation, hostile manifests, link and junction handling, name comparison, partial failures, rollback.
- **Randomized safety test of restore**: it generates sequences of manifests from a small alphabet of paths, kinds and link targets, restores them in order over disks that may hold links of their own, and checks that nothing outside the allowed paths changed. The suite runs 400 generated sequences per run with a fixed seed, so a failure can be replayed.
- **Engine**: the per-profile pipeline, isolation proof, reconciliation, leak scan, interruption, leftovers sweep, status and accept.
- **CLI**: arguments, exit codes, terminal-output sanitising.
- **Agent drivers**: Claude Code, Codex and OpenCode.
- **Filesystem and platform code**: private permissions, path comparison, run lock, directory links (junctions on Windows).

Unit tests use a fake `gentle-ai` implemented by the test binary itself (works on Windows), temporary homes and per-package fixtures. Nothing touches your real `HOME`.

## Integration tests against real Gentle AI

They are skipped unless you opt in, because they need the real tools:

```sh
KUNSHI_INTEGRATION=1 go test ./internal/engine -run Integration -v
```

Set `KUNSHI_GENTLE_AI` to the binary (otherwise the first one on `PATH`). The Codex/OpenCode test also needs the `opencode` CLI on `PATH` and is skipped with a message without it. The test points `HOME`, `GENTLE_AI_HOME`, `XDG_*` and `TMPDIR` at a temporary directory and checks the real home is untouched.

## What was run

| Check | Result |
| --- | --- |
| Full suite on macOS (arm64) | run |
| Full suite on Linux arm64, in a container, as a non-root user | run |
| Full suite on Windows 11 arm64, in a virtual machine | run |
| Integration tests against stock gentle-ai 5.1.0 and 5.3.0 | passed |
| Randomized restore test, extended runs | tens of thousands of generated sequences on macOS and Linux, thousands on Windows, with zero escapes outside the profile root |
| Coverage of the code changed in the last hardening round | at least 85% of lines and at least 85% of branches |
| Real use | the author uses it daily with two Claude Code profiles; a real sync with gentle-ai 5.3.0 left the instruction file byte-identical |

The latest upstream release at the time of writing, v5.3.1, has not been tested.

## What was not run yet

- Windows amd64 and Linux amd64 on real hardware.
- File symlinks on Windows without the privilege (those tests skip themselves).
- Cancel-by-signal on Windows.
- Continuous integration: a workflow that runs `go vet` and `go test ./...` on Ubuntu, macOS and Windows was added with the first public release and has no history yet.

## How tests skip themselves

On CI there is no gentle-ai binary and Windows accounts lack the symlink privilege. Tests that need them skip with a reason: the integration tests need `KUNSHI_INTEGRATION=1`; tests that need file symlinks, or directory links where neither can be created, skip when the system refuses to create one.

## Run it yourself

```sh
go vet ./...
go test ./...
GOOS=windows go vet ./...   # cross-compile check from another OS
```
