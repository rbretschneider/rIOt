package maintenance

// The second answer of "proof that a package is current" (AD-013, S8-03): does a
// pin hide a newer version from apt? A pinned member shows "0 not upgraded" and no
// kept-back block, so the first answer alone would take it for current.
//
// Three pieces of evidence are tried in this order; the first that decides wins,
// and without any the answer is "not known", which only ever refuses.
//
//  1. Security only: a counted or dropped list offers a higher version of the
//     member than the installed one. apt's candidate is the installed version, so
//     a pin must be the reason. The member is pinned.
//  2. The host has no pin at all (no preferences file, no entry in preferences.d,
//     no APT::Default-Release). Nothing can hide a version. The member is not pinned.
//  3. A plan without pins (apt-get -s dist-upgrade with the three options of
//     noPinsOptions), run at most once per run and parsed and resolved like F. The
//     member moves or is kept back in it: pinned. It does not move and the
//     plan proves it current: not pinned. Anything else, including a failed, cut or
//     unreadable plan: not known.

// pinEvidence is the pinOracle of a run. Its zero value knows nothing.
type pinEvidence struct {
	state *dpkgState
	cmp   func(a, b string) int

	// offers are the lists of evidence 1; nil when the target is not Security only.
	counted, dropped *indexOffers

	// noPins is evidence 2, filled in by the section from what it read of the host.
	noPins bool

	// noPinsPlan runs evidence 3. It is called at most once; its result is kept.
	noPinsPlan func() (*simPlan, error)

	ran       bool
	plan      *simPlan
	planError error
}

// member implements pinOracle.
func (e *pinEvidence) member(p installedPackage) pinVerdict {
	if e == nil {
		return pinUnknown
	}
	if e.cmp != nil {
		for _, o := range []*indexOffers{e.counted, e.dropped} {
			if o != nil && o.OffersHigher(p.Name, p.Arch, p.Version, e.cmp) {
				return pinPinned
			}
		}
	}
	if e.noPins {
		return pinNone
	}
	if e.noPinsPlan == nil || e.state == nil || e.cmp == nil {
		return pinUnknown
	}
	if !e.ran {
		e.ran = true
		e.plan, e.planError = e.noPinsPlan()
	}
	if e.planError != nil || e.plan == nil {
		return pinUnknown
	}
	changes, err := e.plan.Resolve(e.state, e.cmp)
	if err != nil {
		return pinUnknown
	}
	for _, c := range changes {
		if c.Name == p.Name && (c.Arch == p.Arch || c.Arch == "") {
			return pinPinned
		}
	}
	switch e.plan.proof(e.state, p.Name, p.Arch) {
	case proofCurrent:
		return pinNone
	case proofKeptBack:
		return pinPinned
	default:
		return pinUnknown
	}
}
