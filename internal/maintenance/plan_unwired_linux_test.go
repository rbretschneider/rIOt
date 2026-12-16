//go:build linux

package maintenance

import "testing"

func TestUnwired_PD_AC070_OldCommandCheckRefusesEveryNewCommand(t *testing.T) {
	plan := PlanArgv{Tokens: []string{"aa", "bb:i386"}, ListFiles: []string{"/var/lib/apt/lists/x_Packages.lz4"}, MarkTokens: []string{"aa"}}
	inst, _ := InstallCommand(plan.Tokens)
	proof, _ := ProofCommand(plan.Tokens)
	dl, _ := DownloadCommand(plan.Tokens)
	mark, _ := MarkAutoCommand(plan.MarkTokens)
	cat, _ := CatFileCommand(plan.ListFiles[0])
	// The audit command is the one command both lists share, by design: the new
	// list repeats the old one's `dpkg --audit`. It is not a new capability.
	shared := AuditCommand()
	for _, c := range []PlanCommand{inst, proof, dl, mark, cat, StrictRefreshCommand(), FullPlanCommand(), IndexTargetsCommand(),
		StateQueryCommand(), NativeArchCommand(), CheckCommand()} {
		if CommandAllowed(c.Path, c.Args) {
			t.Errorf("[AC-070] the existing command check accepts the new command %s %v", c.Path, c.Args)
		}
		if HoldCommandAllowed(c.Path, c.Args) {
			t.Errorf("[AC-070] the existing hold command check accepts the new command %s %v", c.Path, c.Args)
		}
	}
	if !CommandAllowed(shared.Path, shared.Args) {
		t.Errorf("[AC-070] the existing check must keep allowing dpkg --audit")
	}
}
