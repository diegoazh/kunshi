# Install and uninstall

## Requirements

- A stock **Gentle AI™** binary (`gentle-ai`) you trust. kunshi executes it on every sync, with your user's rights.
- **Go 1.26.1 or newer** to install with `go install` or to build from source (see `go.mod`).
- macOS, Linux or Windows. See [Testing](/testing) for what has been run where.
- On Windows, upstream gentle-ai publishes no binaries as of the versions tested; build `gentle-ai.exe` from source and put its absolute path in `gentle_ai:`.
- For OpenCode profiles, the `opencode` CLI on `PATH` (gentle-ai runs `opencode --version` while syncing an OpenCode profile).

## Install

### Homebrew (macOS, Linux)

```sh
brew install diegoazh/tap/kunshi
```

### Scoop (Windows)

```sh
scoop bucket add diegoazh https://github.com/diegoazh/scoop-bucket
scoop install kunshi
```

### Packages and archives

Download from [GitHub Releases](https://github.com/diegoazh/kunshi/releases) and check the file against `checksums.txt`:

- `.deb` (Debian, Ubuntu): `sudo dpkg -i kunshi_<version>_linux_<arch>.deb`
- `.rpm` (Fedora, RHEL, openSUSE): `sudo rpm -i kunshi_<version>_linux_<arch>.rpm`
- `.tar.gz` (macOS, Linux) or `.zip` (Windows): unpack and put `kunshi` on your `PATH`.

The release binaries are not code-signed. The Homebrew package clears the macOS quarantine flag for you; for a downloaded archive on macOS, run `xattr -d com.apple.quarantine kunshi` once.

### With Go

```sh
go install github.com/diegoazh/kunshi/cmd/kunshi@latest
```

The binary lands in `$(go env GOPATH)/bin` (usually `~/go/bin`); make sure that directory is on your `PATH`.

## Build from source

```sh
git clone https://github.com/diegoazh/kunshi.git
cd kunshi
go build -trimpath -o ~/.local/bin/kunshi ./cmd/kunshi
```

`-trimpath` keeps the build machine's directories (home, module cache, Go root) out of the binary; use it for any binary you share.

Check it runs:

```sh
kunshi help
```

## Uninstall

kunshi has no installer and no background service, so removing it is deleting files. Nothing in your profile roots is touched by uninstalling.

**1. Optional: put a profile back first.** Backups live in the state directory, so do this before you delete it. List a profile's backups, then restore one:

```sh
kunshi status --profile NAME
kunshi restore --profile NAME --backup ID
```

A backup is taken before a sync that changes something, so it holds the files as they were before that sync. See [Backups and restore](/backups-and-restore).

**2. Remove the binary.** Use the tool you installed with:

```sh
brew uninstall kunshi          # Homebrew
scoop uninstall kunshi         # Scoop
sudo apt remove kunshi         # .deb
sudo rpm -e kunshi             # .rpm
```

Otherwise delete the file you installed (`$(go env GOPATH)/bin/kunshi`, the unpacked archive, or the path you built to).

**3. Remove its own data.**

| What | Where | Safe to delete? |
| --- | --- | --- |
| Config | `~/.config/kunshi/` (or the file you pass with `--config`) | Yes. Only your configuration is lost. |
| State directory | `$KUNSHI_STATE_DIR`, else `$XDG_STATE_HOME/kunshi`, else `~/.local/state/kunshi` | Yes, once you no longer need the backups in it. It holds `backups/`, `gentle-ai-home/<profile>/` (a persistent gentle-ai home for each extra profile), `last-sync/` and `upstream/`. Backups may contain tokens. |
| Leftover temporary homes | `kunshi-*` directly under your temp directory | Normally removed after each run. After a `kill -9` or a power cut a few may remain; they hold a copy of a profile's state file. The next non-dry-run `sync` removes them; a leftover from a `--dry-run` is removed only once it is more than one hour old. |

**What you must not delete by mistake:** your profile roots (`~/.claude`, `~/.claude-work`, `~/.codex`, ...) and your gentle-ai installation. They belong to the agents and to gentle-ai, not to kunshi. After uninstalling they keep the content of the last sync.

Also remove any scheduled job or shell alias you created to run `kunshi sync`.
