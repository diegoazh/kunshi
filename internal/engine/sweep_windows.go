//go:build windows

package engine

import (
	"os"

	"golang.org/x/sys/windows"
)

// Variables so tests can make each system call fail.
var (
	tokenUser = func() (*windows.Tokenuser, error) { return windows.GetCurrentProcessToken().GetTokenUser() }
	// ownerSID is the owner of path, as its security descriptor records it.
	ownerSID = func(path string) (*windows.SID, error) {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			return nil, err
		}
		owner, _, err := sd.Owner()
		return owner, err
	}
	adminsSID = func() (*windows.SID, error) { return windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid) }
)

// ownerIsCurrentUser reports whether the owner SID of path is the current
// user. An elevated process creates files owned by the Administrators group
// instead of by the user, so that group counts too, but only when the current
// token is elevated: a directory owned by Administrators that this process did
// not create as an administrator is somebody else's. When the owner cannot be
// read, the answer is no, and nothing is deleted.
func ownerIsCurrentUser(path string, _ os.FileInfo) bool {
	owner, err := ownerSID(path)
	if err != nil || owner == nil {
		return false
	}
	tok := windows.GetCurrentProcessToken()
	user, err := tokenUser()
	if err != nil {
		return false
	}
	admins, err := adminsSID()
	if err != nil {
		return false
	}
	return ownerAllowed(owner, user.User.Sid, admins, tok.IsElevated())
}

// ownerAllowed is the decision of ownerIsCurrentUser.
func ownerAllowed(owner, user, admins *windows.SID, elevated bool) bool {
	return owner.Equals(user) || (elevated && owner.Equals(admins))
}
