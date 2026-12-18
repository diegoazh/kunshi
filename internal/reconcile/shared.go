package reconcile

// SharedAllowlist returns the entries that apply to every agent on the given
// GOOS value: global files stock gentle-ai writes for any agent and tooling
// noise created under HOME. Agent-specific entries live in the agent's driver.
//
// Entries marked "unverified" were derived from the tools' documented paths,
// not observed on that OS.
func SharedAllowlist(goos string) []AllowEntry {
	l := []AllowEntry{
		{".config/gga/**", Discard, "Gentleman Guardian Angel global config (observed with gentle-ai 5.1.0); the default-profile run updates the real HOME"},
		{".local/share/gga/**", Discard, "gga global library files (observed with gentle-ai 5.1.0); same reason as .config/gga"},
		{".cache/**", Discard, "XDG tool caches; not profile state"},
		{".npm/**", Discard, "npm cache and logs from MCP package resolution; not profile state"},
	}
	switch goos {
	case "darwin":
		l = append(l,
			AllowEntry{"Library/Caches/**", Discard, "macOS tool caches (observed: Homebrew tool-selection); not profile state"},
			AllowEntry{"Library/Application Support/go/**", Discard, "Go toolchain telemetry (upload.token, *.count): gentle-ai builds from main run `go version`, which writes it under HOME (reproducible with a bare `HOME=<fresh> go version`); not profile state"},
		)
	case "windows":
		l = append(l,
			AllowEntry{"AppData/Local/go-build/**", Discard, "Go build cache under the temporary LOCALAPPDATA (unverified on Windows)"},
			AllowEntry{"AppData/Roaming/go/**", Discard, "Go toolchain telemetry under the temporary APPDATA (unverified on Windows)"},
			AllowEntry{"AppData/Local/Temp/**", Discard, "temporary files under the temporary LOCALAPPDATA (unverified on Windows)"},
			AllowEntry{"AppData/Roaming/gga/**", Discard, "Gentleman Guardian Angel global config on Windows (observed with gentle-ai 5.3.0 under the temporary APPDATA); the default-profile run updates the real one"},
			AllowEntry{"bin/gga.ps1", Discard, "gga launcher script on Windows (observed with gentle-ai 5.3.0 in the temporary home)"},
			AllowEntry{"AppData/Local/npm-cache/**", Discard, "npm cache and logs (unverified on Windows)"},
		)
	default:
		l = append(l, AllowEntry{".config/go/**", Discard, "Go toolchain telemetry under XDG_CONFIG_HOME on Linux (derived from os.UserConfigDir; unverified)"})
	}
	return l
}
