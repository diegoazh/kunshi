//go:build windows

package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Go's 0700 and 0600 mean nothing on Windows: a directory gets whatever its
// parent's access list inherits, which under a shared location can include
// other users. Directories this tool creates for secrets (state, backups,
// temporary HOMEs) are therefore created with an explicit, protected access
// list: full control for the current user, SYSTEM and Administrators, inherited
// by everything below, and nothing inherited from the parent. Directories that
// already exist are never changed; ReadableByOthers reports them instead.

// Variables so tests can make the token and the SDDL parser fail.
var (
	tokenUser = func() (*windows.Tokenuser, error) { return windows.GetCurrentProcessToken().GetTokenUser() }
	parseSDDL = windows.SecurityDescriptorFromString
)

// privateSDDL builds that access list for the current user.
func privateSDDL() (string, error) {
	u, err := tokenUser()
	if err != nil {
		return "", err
	}
	return "D:P(A;OICI;FA;;;" + u.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)", nil
}

// MkdirPrivate creates one directory with the protected access list above.
// The list is part of the creation, so the directory is never visible with an
// inherited one. It fails if the path exists.
func MkdirPrivate(path string) error {
	sddl, err := privateSDDL()
	if err != nil {
		return err
	}
	sd, err := parseSDDL(sddl)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	if err := windows.CreateDirectory(name, sa); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	return nil
}

// MkdirAllPrivate creates path and any missing parents with MkdirPrivate.
// Directories that exist are left as they are.
func MkdirAllPrivate(path string) error {
	path = filepath.Clean(path)
	if st, err := os.Stat(path); err == nil {
		if st.IsDir() {
			return nil
		}
		return &os.PathError{Op: "mkdir", Path: path, Err: windows.ERROR_ALREADY_EXISTS}
	}
	if parent := filepath.Dir(path); parent != path {
		if err := MkdirAllPrivate(parent); err != nil {
			return err
		}
	}
	if err := MkdirPrivate(path); err != nil && !os.IsExist(err) {
		return err
	}
	return nil
}

// ReadableByOthers describes the principals, other than the current user,
// SYSTEM and Administrators, that the access list of dir lets read it (or
// everyone, when the list is empty of restrictions). It returns "" when there
// are none and also when the list cannot be read: the caller only warns.
func ReadableByOthers(dir string) string {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return ""
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return ""
	}
	if acl == nil {
		return "everyone (no access list)"
	}
	trusted := trustedSIDs()
	var names []string
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		if ace.Mask&readMask == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if isTrusted(sid, trusted) {
			continue
		}
		names = append(names, sidName(sid))
	}
	return strings.Join(names, ", ")
}

// readMask: FILE_LIST_DIRECTORY / FILE_READ_DATA, GENERIC_READ and GENERIC_ALL.
const readMask = 0x1 | 0x80000000 | 0x10000000

func trustedSIDs() []*windows.SID {
	var out []*windows.SID
	if u, err := tokenUser(); err == nil {
		out = append(out, u.User.Sid)
	}
	for _, s := range []string{"S-1-5-18", "S-1-5-32-544", "S-1-3-0"} { // SYSTEM, Administrators, CREATOR OWNER
		if sid, err := windows.StringToSid(s); err == nil {
			out = append(out, sid)
		}
	}
	return out
}

func isTrusted(sid *windows.SID, trusted []*windows.SID) bool {
	for _, t := range trusted {
		if sid.Equals(t) {
			return true
		}
	}
	return false
}

func sidName(sid *windows.SID) string {
	if account, domain, _, err := sid.LookupAccount(""); err == nil {
		if domain != "" {
			return domain + `\` + account
		}
		return account
	}
	return sid.String()
}
