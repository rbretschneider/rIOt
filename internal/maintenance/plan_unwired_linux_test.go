//go:build linux

package maintenance

import "testing"

func TestUnwired_PD_S8_OldCommandCheckRefusesEveryNewCommand(t *testing.T) {
	plan := planArgv{Tokens: []string{"aa", "bb:i386"}, Confirmed: true, Installed: true, ListFiles: []string{"/var/lib/apt/lists/x_Packages.lz4"}, MarkTokens: []string{"aa"}}
	inst, _ := installCommand(plan.Tokens)
	proof, _ := proofCommand(plan.Tokens)
	dl, _ := downloadCommand(plan.Tokens)
	mark, _ := markAutoCommand(plan.MarkTokens)
	cat, _ := catFileCommand(plan.ListFiles[0])
	// The audit command is the one command both lists share, by design: the new
	// list repeats the old one's `dpkg --audit`. It is not a new capability.
	shared := auditCommand()
	for _, c := range []planCommand{inst, proof, dl, mark, cat, StrictRefreshCommand(), fullPlanCommand(), indexTargetsCommand(),
		stateQueryCommand(), nativeArchCommand(), checkCommand()} {
		if CommandAllowed(c.Path, c.Args) {
			t.Errorf("[S8] the existing command check accepts the new command %s %v", c.Path, c.Args)
		}
		if HoldCommandAllowed(c.Path, c.Args) {
			t.Errorf("[S8] the existing hold command check accepts the new command %s %v", c.Path, c.Args)
		}
	}
	if !CommandAllowed(shared.Path, shared.Args) {
		t.Errorf("[S8] the existing check must keep allowing dpkg --audit")
	}
}
