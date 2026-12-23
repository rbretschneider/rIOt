package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// refusal is a failure before the swap: a token and plain words.
type refusal struct{ token, words string }

func (r *refusal) Error() string { return launchproto.Message(r.token, r.words) }

func refuse(token, format string, args ...any) *refusal {
	return &refusal{token: token, words: fmt.Sprintf(format, args...)}
}

// AssetName is the release asset of this machine's agent.
func AssetName(goos, goarch string) string {
	n := "riot-agent-" + goos + "-" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

// readStaged reads one staged file once, within its limit.
func readStaged(path string, limit int64, missing string, whenMissing func() *refusal) ([]byte, *refusal) {
	data, err := launchproto.ReadBounded(path, limit)
	switch {
	case err == nil:
		return data, nil
	case errors.Is(err, launchproto.ErrTooLarge):
		return nil, refuse(launchproto.TokTooLarge, "%s is larger than %d bytes", missing, limit)
	case errors.Is(err, os.ErrNotExist):
		return nil, whenMissing()
	default:
		return nil, refuse(launchproto.TokStateUnreadable, "%s could not be read: %v", missing, err)
	}
}

// VerifyRelease checks the signature over the list, the exact asset entry and
// the SHA-256 of the agent bytes. It is shared by the launcher, `stage` and
// `verify`.
func VerifyRelease(d Deps, agent, list, sig []byte, asset string) (sum string, r *refusal) {
	pub, err := d.PublicKey()
	if err != nil {
		return "", refuse(launchproto.TokSignatureInvalid, "no usable release key: %v", err)
	}
	if err := releasekey.VerifySignature(pub, list, sig); err != nil {
		return "", refuse(launchproto.TokSignatureInvalid, "%v", err)
	}
	want, err := releasekey.ExpectedChecksum(list, asset)
	if err != nil {
		return "", refuse(launchproto.TokEntryMissing, "%v", err)
	}
	h := sha256.Sum256(agent)
	sum = hex.EncodeToString(h[:])
	if !strings.EqualFold(want, sum) {
		return "", refuse(launchproto.TokHashMismatch, "the file has hash %s, the signed list says %s", sum, want)
	}
	return sum, nil
}

// preflight verifies the staged release and writes the verified bytes to the
// incoming file (AD-004). It returns the hash of the agent and the version
// that runs now ("" when there is no current agent).
func (e *Engine) preflight(p launchproto.Pending) (sum string, err error) {
	if terr := e.d.Trust(trustpath.Options{}); terr != nil {
		return "", refuse(launchproto.TokUnsafeFolder, "%s", trustpath.Describe(terr))
	}
	l := e.cfg.Layout
	sigB, r := readStaged(filepath.Join(l.StagedDir, launchproto.FileSignature), launchproto.MaxMetaBytes, "the signature", func() *refusal {
		return refuse(launchproto.TokSignatureMissing, "the staged release has no signature")
	})
	if r != nil {
		return "", r
	}
	list, r := readStaged(filepath.Join(l.StagedDir, launchproto.FileChecksums), launchproto.MaxMetaBytes, "the checksum list", func() *refusal {
		return refuse(launchproto.TokListMissing, "the staged release has no checksum list")
	})
	if r != nil {
		return "", r
	}
	agent, r := readStaged(filepath.Join(l.StagedDir, filepath.Base(l.AgentPath)), launchproto.MaxAgentBytes, "the agent file", func() *refusal {
		return refuse(launchproto.TokHashMismatch, "the staged agent file is missing")
	})
	if r != nil {
		return "", r
	}
	sum, r = VerifyRelease(e.d, agent, list, sigB, AssetName(e.cfg.GOOS, e.cfg.GOARCH))
	if r != nil {
		return "", r
	}
	if sum != p.SHA256 {
		return "", refuse(launchproto.TokHashMismatch, "the file has hash %s, the request names %s", sum, p.SHA256)
	}
	if !e.skipVersionCheck {
		if r := e.checkVersions(agent, p); r != nil {
			return "", r
		}
	}
	_ = os.Remove(l.IncomingPath)
	werr := e.hit("write-incoming") // a test fault stands for the write error
	if werr == nil {
		werr = writeExclusive(l.IncomingPath, agent, 0o755)
	}
	if werr != nil {
		os.Remove(l.IncomingPath)
		if isCrash(werr) {
			return "", werr
		}
		if isNoSpace(werr) {
			return "", refuse(launchproto.TokNoSpace, "not enough disk space for the new agent")
		}
		return "", refuse(launchproto.TokCopyFailed, "the new agent could not be written: %v", werr)
	}
	return sum, e.hit("accept-incoming")
}

// checkVersions applies FR-006 and SEC-010 on the verified bytes in memory.
func (e *Engine) checkVersions(agent []byte, p launchproto.Pending) *refusal {
	got, err := EmbeddedVersion(agent)
	if err != nil {
		return refuse(launchproto.TokVersionUnread, "the version of the new agent cannot be read: %v", err)
	}
	if got != p.TargetVersion {
		return refuse(launchproto.TokVersionMismatch, "the file is version %s, the request says %s", got, p.TargetVersion)
	}
	cur, err := launchproto.ReadBounded(e.cfg.Layout.AgentPath, launchproto.MaxAgentBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil // a fresh install has no running version
	}
	if err != nil {
		return refuse(launchproto.TokVersionUnread, "the running agent cannot be read: %v", err)
	}
	running, err := EmbeddedVersion(cur)
	if err != nil {
		return refuse(launchproto.TokVersionUnread, "the version of the running agent cannot be read: %v", err)
	}
	c, err := compareVersions(got, running)
	if err != nil {
		return refuse(launchproto.TokVersionUnread, "versions cannot be compared")
	}
	if c < 0 || (c == 0 && p.Origin != launchproto.OriginInstall) {
		return refuse(launchproto.TokVersionNotNewer, "version %s is not newer than the running %s", got, running)
	}
	return nil
}
