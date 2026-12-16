package trustpath

// Added by QA Engineer (AGENT-UPDATE-001).

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Covers FR-031, AC-031, SEC-001. QA finding Q-01: a folder that somebody created
// by hand below C:\ProgramData (the way README tells operators to make
// %PROGRAMDATA%\riot) inherits "Users: create files and folders" from its parent.
// That entry is not inherit-only on the child, so the strict rule for our own
// folders refuses it, and the move of an existing Windows install ends with
// exit 4 before anything is read. The ACE below is what Windows gives such a
// folder (write data, append data, write EA, write attributes; container
// inherit; inherited flag). The test pins the rule; the report explains the effect.
// Added by QA Engineer.
func TestQA_SEC001_HandMadeProgramDataChildIsRefusedByTheOwnFolderRule(t *testing.T) {
	const users = "S-1-5-32-545"
	const flagsContainerInherit, flagInherited = 0x02, 0x10
	mask := uint32(0x2 | 0x4 | 0x10 | 0x100)
	err := EvalACE(true, 0, flagsContainerInherit|flagInherited, mask, users)
	assert.Error(t, err, "an inherited Users create-rights entry on our own folder is unsafe")
	// The same entry on the ancestor (C:\ProgramData itself) is fine.
	assert.NoError(t, EvalACE(false, 0, flagsContainerInherit, mask, users))
}

// Covers SEC-007: more shapes of macOS access list text. Anything that is not an
// exactly known entry is unsafe; a deny entry never makes a folder safe or unsafe.
// Added by QA Engineer.
func TestQA_SEC007_MoreAccessListShapes(t *testing.T) {
	head := "drwxr-xr-x@ 3 root  wheel  96 Jan  1 00:00 /opt/riot\n"
	cases := []struct {
		name, out string
		bad       bool
	}{
		{"allow write after a deny", head + " 0: user:a deny write\n 1: user:a allow write\n", true},
		{"upper case right is not known", head + " 0: user:a allow WRITE\n", true},
		{"trailing words after the rights", head + " 0: user:a allow list extra\n", true},
		{"tab in an entry", head + " 0:\tuser:a allow write\n", true},
		{"empty second line only", head + "\n", false},
		{"entry number missing", head + "user:a allow write\n", true},
		{"writesecurity", head + " 0: group:admin allow writesecurity\n", true},
		{"writeextattr", head + " 0: group:admin allow writeextattr\n", true},
		{"only_inherit with read", head + " 0: group:admin allow list,only_inherit\n", false},
		{"inherited deny", head + " 0: group:admin inherited deny write\n", false},
	}
	for _, c := range cases {
		err := ParseACL(c.out)
		if c.bad {
			assert.Error(t, err, c.name)
		} else {
			assert.NoError(t, err, c.name)
		}
	}
}
