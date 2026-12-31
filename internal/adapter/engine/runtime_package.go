package engine

import (
	"crypto/ed25519"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/sdk/agentruntime"
)

func managedProfile(dp config.DelegateProfile) bool {
	return dp.RuntimePin != "" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(dp.Protocol)), "agentruntime")
}

// The operator configuration supplies the trusted identity, never the package.
// Missing, malformed and unapproved packages leave the slot unavailable.
func loadRuntime(slot *delegate.RuntimeSlot, state, pin string) {
	parts := strings.Split(pin, ":")
	if len(parts) != 4 || !filepath.IsAbs(state) {
		return
	}
	pub, e := hex.DecodeString(parts[2])
	if e != nil || len(pub) != ed25519.PublicKeySize {
		return
	}
	digest, e := hex.DecodeString(parts[3])
	if e != nil || len(digest) != 32 {
		return
	}
	approved := agentruntime.Pin{Runtime: slot.Name(), ID: parts[0], Version: parts[1], Publisher: pub, Digest: [32]byte(digest)}
	dir := filepath.Join(state, "runtime-packages", hex.EncodeToString(digest))
	read := func(name string, limit int64) []byte {
		path := filepath.Join(dir, name)
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() > limit {
			return nil
		}
		f, e := os.Open(path)
		if e != nil {
			return nil
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, limit+1))
		if e != nil || int64(len(b)) > limit {
			return nil
		}
		return b
	}
	data, sig := read("runtime.json", 65536), read("runtime.sig", ed25519.SignatureSize)
	if err := slot.Install(approved, data, sig); err != nil {
		return
	}
}
