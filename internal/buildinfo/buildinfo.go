// Package buildinfo carries the daemon's build identity. Every value has an
// honest default ("dev"/"unknown") and is overridden at link time:
//
//	go build -ldflags "-X github.com/agenttarmac/agenttarmac/internal/buildinfo.Version=v0.3.0 \
//	  -X github.com/agenttarmac/agenttarmac/internal/buildinfo.Commit=$(git rev-parse HEAD) \
//	  -X github.com/agenttarmac/agenttarmac/internal/buildinfo.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
//
// A locally built binary therefore says "dev" instead of impersonating a
// release, and /healthz can tell the phone shell exactly which build it talks
// to (vibe-opt #2).
package buildinfo

// Injected at link time; see the package comment for the ldflags form.
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = "unknown"
	// Dirty is "true" when the working tree had uncommitted changes at build
	// time. Kept as a string so an ldflags override is all it takes.
	Dirty = ""
)

// ShortCommit returns the first 7 characters of Commit, or "" when unknown.
func ShortCommit() string {
	if Commit == "" || Commit == "unknown" {
		return ""
	}
	if len(Commit) > 7 {
		return Commit[:7]
	}
	return Commit
}

// Display is the compact identity shown in logs, the console status line and
// /healthz: "v0.3.0+abc1234" (plus "-dirty" for a modified tree).
func Display() string {
	v := Version
	if c := ShortCommit(); c != "" {
		v += "+" + c
	}
	if Dirty == "true" {
		v += "-dirty"
	}
	return v
}
