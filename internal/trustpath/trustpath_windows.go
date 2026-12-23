package trustpath

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func readSecurity(path string) (owner string, aces []aceInfo, err error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", nil, err
	}
	o, _, err := sd.Owner()
	if err != nil || o == nil {
		return "", nil, errors.New("owner cannot be read")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return "", nil, errors.New("no access list (DACL) is set")
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return "", nil, err
		}
		info := aceInfo{typ: ace.Header.AceType, flags: ace.Header.AceFlags, mask: uint32(ace.Mask)}
		// Only the two basic entry types have the SID at this place. EvalACE refuses
		// or ignores every other type without looking at the SID.
		if info.typ == aceTypeAllowed || info.typ == aceTypeDenied {
			info.sid = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		}
		aces = append(aces, info)
	}
	return o.String(), aces, nil
}

type aceInfo struct {
	typ, flags uint8
	mask       uint32
	sid        string
}

func notLink(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return errors.New("is a link or reparse point")
	}
	return nil
}

func check(path string, own bool) error {
	if err := notLink(path); err != nil {
		return err
	}
	owner, aces, err := readSecurity(path)
	if err != nil {
		return err
	}
	if !TrustedOwner(owner) {
		return fmt.Errorf("owned by %s, not SYSTEM or Administrators", owner)
	}
	for _, a := range aces {
		if err := EvalACE(own, a.typ, a.flags, a.mask, a.sid); err != nil {
			return err
		}
	}
	return nil
}

func checkOwn(path string) error      { return check(path, true) }
func checkAncestor(path string) error { return check(path, false) }
