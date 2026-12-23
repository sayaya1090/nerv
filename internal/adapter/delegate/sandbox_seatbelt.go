package delegate

import (
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"path/filepath"
	"strings"
)

func buildDarwinSeatbeltProfile(
	realWork, realHome, realRunTmp, _ string,
	allowedReadFiles, deniedReads []string,
	spec SandboxSpec,
) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")

	// 1. Isolate NERV's coordinator runtime root (`nerv-runtime-<uid>`, holding all schemas and sibling runs'
	//    HOME/TMPDIR) AND (in open zone) the entire host Home directory (~) by default, then re-allow ONLY
	//    this run's declared Workdir, isolated HOME, isolated TMPDIR, and explicit schema/binary files!
	if rtRoot, err := NervRuntimeTempRoot(); err == nil {
		realRTRoot := evalOrAbs(rtRoot)
		fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", realRTRoot)
		fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", realRTRoot)
	}
	if spec.Zone == zone.Open {
		if hostHome, err := os.UserHomeDir(); err == nil && hostHome != "" {
			realHostHome := evalOrAbs(hostHome)
			fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", realHostHome)
			fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", realHostHome)
		}
	}
	if realWork != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realWork)
	}
	if realHome != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realHome)
	}
	if realRunTmp != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realRunTmp)
	}
	for _, rf := range allowedReadFiles {
		if rf != "" {
			fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", filepath.Dir(rf))
			fmt.Fprintf(&b, "(allow file-read* (literal %q))\n", rf)
		}
	}
	for _, sub := range spec.AllowedReadSubpaths {
		if sub != "" {
			realSub := evalOrAbs(sub)
			fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realSub)
		}
	}

	// 2. Kernel-enforced Read Confinement: block host credential dirs (~/.ssh, ~/.aws, ...) AND
	//    all zone-forbidden paths (internal repository, secure ledgers, nerv.toml) AFTER tmp rules so deny wins!
	for _, dp := range deniedReads {
		if dp == "" || dp == realWork || dp == realHome || dp == realRunTmp {
			continue
		}
		if info, err := os.Stat(dp); err == nil && !info.IsDir() {
			fmt.Fprintf(&b, "(deny file-read* (literal %q))\n", dp)
		} else {
			fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", dp)
		}
		if realHome != "" && strings.HasPrefix(realHome, dp+string(filepath.Separator)) {
			for anc := filepath.Dir(realHome); len(anc) >= len(dp) && strings.HasPrefix(anc, dp); anc = filepath.Dir(anc) {
				fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", anc)
				if anc == dp {
					break
				}
			}
			fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realHome)
		}
	}

	// Resolve the /tmp parent even before the web credential directory exists.
	fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", filepath.Join(evalOrAbs(filepath.Dir(webcred.Directory())), filepath.Base(webcred.Directory())))

	// 3. Kernel-enforced Write Confinement:
	//    NEVER allow writes to global /tmp or os.TempDir()!
	//    Writes are restricted strictly to /dev/null, this run's isolated HOME, this run's isolated TMPDIR,
	//    and (for Execute only) realWork!
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/ptmx\") (literal \"/dev/tty\") (regex #\"^/dev/ttys[0-9]+$\"))\n")
	b.WriteString("(allow file-ioctl (literal \"/dev/ptmx\") (literal \"/dev/tty\") (regex #\"^/dev/ttys[0-9]+$\"))\n")
	b.WriteString("(allow pseudo-tty)\n")
	if realHome != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realHome)
	}
	if realRunTmp != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realRunTmp)
	}
	if !spec.ReadOnlyWorkdir && realWork != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realWork)
		if !spec.AllowProtectedWrites {
			for _, rel := range ProtectedHarnessRelPaths {
				cand := filepath.Join(realWork, filepath.FromSlash(rel))
				fmt.Fprintf(&b, "(deny file-write* (literal %q))\n", cand)
				fmt.Fprintf(&b, "(deny file-write* (subpath %q))\n", cand)
			}
		}
	} else if spec.ReadOnlyWorkdir && realWork != "" && len(spec.ConsultWritableRelPaths) > 0 {
		if writablePaths, wErr := resolveConsultWritableAbsPaths(realWork, spec.ConsultWritableRelPaths); wErr == nil {
			for _, wp := range writablePaths {
				fmt.Fprintf(&b, "(allow file-write* (literal %q))\n", wp)
				fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", wp)
			}
		}
	}

	// 4. Kernel-enforced Network Egress Confinement:
	//    - airgapped / vpc-private (`IsolateSecureNetwork`) or open `EnforceOpenProxy`: block ALL internet AND host Unix-socket
	//      outbound except the single authorized local TCP proxy port (`localhost:<port>`).
	//    - hybrid-zones default (`!IsolateSecureNetwork`): allow public internet research/package/GitHub queries while
	//      blocking unauthorized host loopback ports (unless `AllowHostLoopback` is set for native local CLI model servers).
	if (spec.Zone == zone.Secure && spec.IsolateSecureNetwork) || spec.EnforceOpenProxy {
		b.WriteString("(deny network-outbound)\n")
		if port := extractLoopbackPort(spec.AllowedLocalURL); port != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", port)
		}
		if strings.TrimSpace(spec.ExtraAllowedLocalPort) != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", strings.TrimSpace(spec.ExtraAllowedLocalPort))
		}
	} else if spec.Zone == zone.Open || (spec.Zone == zone.Secure && !spec.AllowHostLoopback) {
		b.WriteString("(deny network-outbound (remote ip \"localhost:*\"))\n")
		if isLoopbackHost(spec.AllowedLocalURL) {
			if port := extractLoopbackPort(spec.AllowedLocalURL); port != "" {
				fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", port)
			}
		}
		if strings.TrimSpace(spec.ExtraAllowedLocalPort) != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", strings.TrimSpace(spec.ExtraAllowedLocalPort))
		}
	}
	if spec.PeerSocket != "" {
		fmt.Fprintf(&b, "(allow network-outbound (remote unix-socket (path-literal %q)))\n", spec.PeerSocket)
	}

	return b.String()
}
