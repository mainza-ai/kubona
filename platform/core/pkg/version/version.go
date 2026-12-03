// Package version carries the build version shown by the daemon, the A2A
// card, and the console About panel.
//
// The default is "dev". Release builds inject the tag at link time:
//
//	go build -ldflags "-X github.com/mainza-ai/kubona/core/pkg/version.Version=v0.3.0"
//
// A literal in source is not a version; it is a stale claim waiting to
// happen (the 2026-10-29 stale-state audit found "0.2.0-ts-go" hardcoded in
// three places). Keep this the only default.
package version

import "runtime/debug"

// Version is the build version. Overridden with -ldflags at release time.
// When uninjected ("dev"), init enriches it with Go VCS build info if present.
var Version = "dev"

// Commit is the exact source revision injected at image-build time
// (“-X .../version.Commit=$(git rev-parse HEAD)“). Docker builds exclude
// .git from the context, so Go VCS stamping is unavailable there; without
// this injection a publication archive cannot state the code it came from.
var Commit = ""

// BuiltAt is the UTC image-build timestamp injected at link time. It lets a
// reader distinguish "which commit" from "how old is this deployment".
var BuiltAt = ""

func init() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	var rev, vcsTime string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			vcsTime = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if (Commit == "" || Commit == "unknown") && rev != "" {
		if len(rev) > 12 {
			Commit = rev[:12]
		} else {
			Commit = rev
		}
	}
	if (BuiltAt == "" || BuiltAt == "unknown") && vcsTime != "" {
		BuiltAt = vcsTime
	}
	if Version != "dev" || rev == "" {
		return
	}
	short := rev
	if len(short) > 8 {
		short = short[:8]
	}
	if dirty {
		Version = "dev-" + short + "-dirty"
	} else {
		Version = "dev-" + short
	}
}
