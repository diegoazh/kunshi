//go:build windows

package fsutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// openParent returns a directory that grants the Users group read access to
// everything created below it, the way a shared location does.
func openParent(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("icacls", p, "/grant", "*S-1-5-32-545:(OI)(CI)R").CombinedOutput(); err != nil {
		t.Skipf("cannot grant Users read access here: %v: %s", err, out)
	}
	return p
}

// dacl returns the access list of path as SDDL.
func dacl(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func TestMkdirPrivateOnlyGrantsTheCurrentUserSystemAndAdministrators(t *testing.T) {
	parent := openParent(t)
	d := filepath.Join(parent, "state")
	if err := MkdirPrivate(d); err != nil {
		t.Fatal(err)
	}
	if got := ReadableByOthers(d); got != "" {
		t.Errorf("a private directory is not readable by others: %s", got)
	}
	sddl := dacl(t, d)
	if !strings.Contains(sddl, "D:P") {
		t.Errorf("the access list must be protected (no inheritance from the parent): %s", sddl)
	}
	for _, other := range []string{";;;BU)", ";;;WD)", ";;;AU)"} {
		if strings.Contains(sddl, other) {
			t.Errorf("unexpected principal %s in %s", other, sddl)
		}
	}
	// What is created below inherits the protected list.
	sub := filepath.Join(d, "backups", "x")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ReadableByOthers(sub); got != "" {
		t.Errorf("a child of a private directory is private: %s", got)
	}
	if err := MkdirPrivate(d); !os.IsExist(err) {
		t.Errorf("an existing directory is an error, got %v", err)
	}
}

func TestMkdirAllPrivateProtectsOnlyWhatItCreates(t *testing.T) {
	parent := openParent(t)
	if got := ReadableByOthers(parent); got == "" {
		t.Fatal("fixture: the shared parent must be readable by others")
	}
	before := dacl(t, parent)
	d := filepath.Join(parent, "a", "b", "state")
	if err := MkdirAllPrivate(d); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(parent, "a"), filepath.Join(parent, "a", "b"), d} {
		if got := ReadableByOthers(p); got != "" {
			t.Errorf("%s created by MkdirAllPrivate is readable by others: %s", p, got)
		}
	}
	if after := dacl(t, parent); after != before {
		t.Errorf("the existing parent's access list changed:\n%s\n%s", before, after)
	}
	// An existing directory is never touched, even when it is open.
	open := filepath.Join(parent, "existing")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	was := dacl(t, open)
	if err := MkdirAllPrivate(open); err != nil {
		t.Fatal(err)
	}
	if dacl(t, open) != was {
		t.Error("an existing directory's access list was changed")
	}
	if got := ReadableByOthers(open); !strings.Contains(got, "Users") {
		t.Errorf("an existing open directory must be reported, not fixed; got %q", got)
	}
	if got := ReadableByOthers(filepath.Join(parent, "missing")); got != "" {
		t.Errorf("an unreadable access list is not a finding: %q", got)
	}
}

func TestMkdirTempPrivate(t *testing.T) {
	parent := openParent(t)
	d, err := MkdirTempPrivate(parent, "kunshi-")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(d), "kunshi-") || ReadableByOthers(d) != "" {
		t.Errorf("%s: %q", d, ReadableByOthers(d))
	}
}

func TestMkdirPrivateAndMkdirAllPrivateReportTheirFailures(t *testing.T) {
	d := t.TempDir()
	if err := MkdirPrivate(filepath.Join(d, "a\x00b")); err == nil {
		t.Error("a path with a NUL character cannot be created")
	}
	file := filepath.Join(d, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAllPrivate(filepath.Join(file, "below")); err == nil {
		t.Error("a directory below a regular file cannot be created")
	}
	if err := MkdirAllPrivate(file); err == nil {
		t.Error("an existing regular file is not a directory")
	}
	// A drive that does not exist: the walk up stops at the root and the
	// creation fails instead of looping.
	if err := MkdirAllPrivate(`Q:\no\such\drive`); err == nil {
		t.Skip("drive Q: exists here")
	}
}

// setDACL replaces dir's access list with the given SDDL, protected.
func setDACL(t *testing.T, dir, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

func TestReadableByOthersReadsOnlyAllowEntriesThatGrantReading(t *testing.T) {
	d := filepath.Join(t.TempDir(), "d")
	if err := MkdirPrivate(d); err != nil {
		t.Fatal(err)
	}
	if got := ReadableByOthers(filepath.Join(d, "missing")); got != "" {
		t.Errorf("an unreadable list is not a warning: %q", got)
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// The user, a deny entry for Everyone, a write-only allow for Everyone: none lets others read.
	setDACL(t, d, "D:P(A;OICI;FA;;;"+u.User.Sid.String()+")(D;OICI;FR;;;WD)(A;OICI;0x2;;;WD)")
	if got := ReadableByOthers(d); got != "" {
		t.Errorf("deny and write-only entries do not make a directory readable: %q", got)
	}
	// Everyone (a name with no domain) and a SID that maps to no account.
	setDACL(t, d, "D:P(A;OICI;FA;;;"+u.User.Sid.String()+")(A;OICI;FR;;;WD)(A;OICI;FR;;;S-1-5-21-1-2-3-9999)")
	got := ReadableByOthers(d)
	if !strings.Contains(got, "Everyone") || !strings.Contains(got, "S-1-5-21-1-2-3-9999") {
		t.Errorf("both principals must be named: %q", got)
	}
}

func TestReadableByOthersFlagsADirectoryWithoutAnAccessList(t *testing.T) {
	d := filepath.Join(t.TempDir(), "d")
	if err := MkdirPrivate(d); err != nil {
		t.Fatal(err)
	}
	// A NULL access list grants everyone full access.
	if err := windows.SetNamedSecurityInfo(d, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, nil, nil); err != nil {
		t.Skipf("cannot set a NULL access list here: %v", err)
	}
	if got := ReadableByOthers(d); !strings.Contains(got, "everyone") {
		t.Errorf("got %q", got)
	}
}

func TestPrivateDirectoriesFailCleanlyWhenTheTokenOrTheSDDLCannotBeUsed(t *testing.T) {
	d := t.TempDir()
	origTok, origParse := tokenUser, parseSDDL
	defer func() { tokenUser, parseSDDL = origTok, origParse }()

	tokenUser = func() (*windows.Tokenuser, error) { return nil, windows.ERROR_NO_TOKEN }
	if err := MkdirPrivate(filepath.Join(d, "a")); err == nil {
		t.Error("without a token user there is no access list")
	}
	// Without the user the trusted list still has the well-known principals, so a
	// directory only the user can read is reported as readable by the user.
	if got := trustedSIDs(); len(got) != 3 {
		t.Errorf("trusted without the token user: %d", len(got))
	}
	tokenUser = origTok

	parseSDDL = func(string) (*windows.SECURITY_DESCRIPTOR, error) { return nil, windows.ERROR_INVALID_PARAMETER }
	if err := MkdirPrivate(filepath.Join(d, "b")); err == nil {
		t.Error("an access list that does not parse")
	}
	for _, n := range []string{"a", "b"} {
		if _, err := os.Stat(filepath.Join(d, n)); err == nil {
			t.Errorf("%s was created despite the failure", n)
		}
	}
}

func TestReadableByOthersOfAMissingDirectoryIsEmpty(t *testing.T) {
	if got := ReadableByOthers(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Errorf("got %q", got)
	}
}
