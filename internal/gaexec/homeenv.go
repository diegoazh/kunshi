package gaexec

import (
	"strings"
)

// unixHomeEnv has nothing beyond HOME and XDG_*.
func unixHomeEnv(string) map[string]string { return nil }

func unixTempEnv(tmp string) map[string]string { return map[string]string{"TMPDIR": tmp} }

// windowsHomeEnv points the Windows user-profile variables into a temporary
// HOME. Stock gentle-ai joins os.UserHomeDir (USERPROFILE) for every path; the
// Go toolchain and npm use APPDATA and LOCALAPPDATA, so those are redirected
// too and their stray writes land where reconcile can see them.
func windowsHomeEnv(home string) map[string]string {
	drive, rest := "", home
	if len(home) >= 2 && home[1] == ':' {
		drive, rest = home[:2], home[2:]
	}
	if rest == "" {
		rest = `\`
	}
	return map[string]string{
		"USERPROFILE":  home,
		"HOMEDRIVE":    drive,
		"HOMEPATH":     rest,
		"APPDATA":      strings.TrimRight(home, `\/`) + `\AppData\Roaming`,
		"LOCALAPPDATA": strings.TrimRight(home, `\/`) + `\AppData\Local`,
	}
}

func windowsTempEnv(tmp string) map[string]string {
	return map[string]string{"TEMP": tmp, "TMP": tmp}
}
