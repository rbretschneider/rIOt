package trustpath

import "fmt"

// Windows rule evaluation on plain values, so it is tested on every system.
// The Windows file only reads owner and entries and calls these functions.

const (
	maskWriteData    = 0x2
	maskAppendData   = 0x4
	maskWriteEA      = 0x10
	maskDeleteChild  = 0x40
	maskWriteAttr    = 0x100
	maskDelete       = 0x10000
	maskWriteDAC     = 0x40000
	maskWriteOwner   = 0x80000
	maskGenericAll   = 0x10000000
	maskGenericWrite = 0x40000000

	aceInheritOnly   = 0x08
	aceTypeAllowed   = 0
	aceTypeDenied    = 1
	aceTypeObjDenied = 6
	aceTypeCbDenied  = 10
	aceTypeCbObjDeny = 12

	sidSystem         = "S-1-5-18"
	sidAdministrators = "S-1-5-32-544"
	sidTrustedInst    = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	sidCreatorOwner   = "S-1-3-0"
	sidCreatorGroup   = "S-1-3-1"
)

const ownWriteMask = maskWriteData | maskAppendData | maskWriteEA | maskDeleteChild | maskWriteAttr |
	maskDelete | maskWriteDAC | maskWriteOwner | maskGenericAll | maskGenericWrite

const ancestorMask = maskDelete | maskDeleteChild | maskWriteDAC | maskWriteOwner | maskGenericAll | maskGenericWrite

// TrustedOwner reports whether sid may own a protected item.
func TrustedOwner(sid string) bool {
	return sid == sidSystem || sid == sidAdministrators || sid == sidTrustedInst
}

// EvalACE judges one DACL entry. own is true for our own folders and files.
func EvalACE(own bool, aceType, flags uint8, mask uint32, sid string) error {
	switch aceType {
	case aceTypeDenied, aceTypeObjDenied, aceTypeCbDenied, aceTypeCbObjDeny:
		return nil // deny entries are ignored
	case aceTypeAllowed:
	default:
		return fmt.Errorf("unknown access entry type %d", aceType)
	}
	if TrustedOwner(sid) {
		return nil
	}
	if own {
		if sid == sidCreatorOwner || sid == sidCreatorGroup {
			return nil
		}
		if mask&ownWriteMask != 0 {
			return fmt.Errorf("%s may write here (rights 0x%x)", sid, mask)
		}
		return nil
	}
	if flags&aceInheritOnly != 0 {
		return nil
	}
	if mask&ancestorMask != 0 {
		return fmt.Errorf("%s may replace or re-permission this folder (rights 0x%x)", sid, mask)
	}
	return nil
}
