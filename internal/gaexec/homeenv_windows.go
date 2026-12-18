//go:build windows

package gaexec

// The user-profile and temp variables of the platform this binary runs on.
var (
	platformHomeEnv = windowsHomeEnv
	platformTempEnv = windowsTempEnv
)
