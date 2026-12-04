//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// restrictedDACL is the access list of the data directory: SYSTEM and the
// Administrators group, full control, inherited by everything created inside.
// The P flag protects it from the permissions of %ProgramData%, which let
// every user create folders and files.
const restrictedDACL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

var (
	sidSystem = mustSID(windows.WinLocalSystemSid)
	sidAdmins = mustSID(windows.WinBuiltinAdministratorsSid)
)

func mustSID(t windows.WELL_KNOWN_SID_TYPE) *windows.SID {
	sid, err := windows.CreateWellKnownSid(t)
	if err != nil {
		panic(err)
	}
	return sid
}

// requireElevated fails unless the process runs with administrator rights.
func requireElevated() error {
	if windows.GetCurrentProcessToken().IsElevated() {
		return nil
	}
	return errors.New("this command needs administrator rights: run it from an elevated prompt")
}

// createRestrictedDir creates path with restrictedDACL from the start, so that
// there is no moment when another user could create something inside it.
func createRestrictedDir(path string) error {
	sd, err := windows.SecurityDescriptorFromString(restrictedDACL)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return windows.CreateDirectory(p, sa)
}

// restrictDir sets restrictedDACL on an existing directory and on everything
// in it that inherits permissions.
func restrictDir(path string) error {
	sd, err := windows.SecurityDescriptorFromString(restrictedDACL)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}

// checkRestricted fails unless only SYSTEM and Administrators can get at path.
// A directory must also keep its own list (protected), a file inherits it.
func checkRestricted(path string, protected bool) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the permissions of %s: %w", path, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read the permissions of %s: %w", path, err)
	}
	if protected && control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("%s inherits its permissions from its parent folder", path)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read the permissions of %s: %w", path, err)
	}
	if dacl == nil {
		return fmt.Errorf("%s has no access list, so everyone can use it", path)
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("read the permissions of %s: %w", path, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue // a deny entry only narrows the access
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.Equals(sidSystem) && !sid.Equals(sidAdmins) {
			return fmt.Errorf("%s grants access to %s, not only to SYSTEM and Administrators", path, accountName(sid))
		}
	}
	return nil
}

// checkOwner fails when path belongs to someone who is neither SYSTEM, the
// Administrators group nor the administrator running the install: an owner can
// always change the permissions, so a folder that another user created
// beforehand in %ProgramData% is not safe for the agent's key.
func checkOwner(path string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the owner of %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read the owner of %s: %w", path, err)
	}
	if owner.Equals(sidSystem) || owner.Equals(sidAdmins) {
		return nil
	}
	if u, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil && owner.Equals(u.User.Sid) {
		return nil
	}
	return fmt.Errorf("%s belongs to %s: delete it, or take ownership of it as Administrator, then install again", path, accountName(owner))
}

// checkNotRedirected fails when path is a link or a junction to somewhere else.
func checkNotRedirected(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("%s is a link to another location", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", path)
	}
	return nil
}

// accountName names a SID for a message, as DOMAIN\name or else as the SID.
func accountName(sid *windows.SID) string {
	if account, domain, _, err := sid.LookupAccount(""); err == nil {
		if domain != "" {
			return domain + `\` + account
		}
		return account
	}
	return sid.String()
}
