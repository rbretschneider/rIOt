package launcher

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ownByAdministrators makes every file this process creates belong to the
// Administrators group. Without it the owner can be the person who runs the
// install script, and the folder check refuses such a file. It fails without
// administrator rights; the commands that need no rights do not care.
func ownByAdministrators() error {
	sid, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_ADJUST_DEFAULT, &tok); err != nil {
		return err
	}
	defer tok.Close()
	owner := struct{ Owner *windows.SID }{sid} // TOKEN_OWNER
	err = windows.SetTokenInformation(tok, windows.TokenOwner, (*byte)(unsafe.Pointer(&owner)), uint32(unsafe.Sizeof(owner)))
	runtime.KeepAlive(sid)
	return err
}
