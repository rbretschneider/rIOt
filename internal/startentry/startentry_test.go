package startentry

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The names are part of the contract with the scripts (ADD 6.7).
func TestStartEntryAD011_Names(t *testing.T) {
	assert.Equal(t, "com.riot.agent", Label)
	assert.Equal(t, "/Library/LaunchDaemons/com.riot.agent.plist", PlistPath)
	assert.Equal(t, "rIOt agent", TaskName)
}
