package buildinfo

import "testing"

func TestDisplay(t *testing.T) {
	oldV, oldC, oldD := Version, Commit, Dirty
	t.Cleanup(func() { Version, Commit, Dirty = oldV, oldC, oldD })

	Version, Commit, Dirty = "dev", "unknown", ""
	if got := Display(); got != "dev" {
		t.Fatalf("default Display() = %q, want dev", got)
	}

	Version, Commit, Dirty = "v0.3.0", "0123456789abcdef", "true"
	if got := Display(); got != "v0.3.0+0123456-dirty" {
		t.Fatalf("Display() = %q", got)
	}
	if got := ShortCommit(); got != "0123456" {
		t.Fatalf("ShortCommit() = %q", got)
	}

	Version, Commit, Dirty = "v0.3.0", "abc", ""
	if got := Display(); got != "v0.3.0+abc" {
		t.Fatalf("short commit Display() = %q", got)
	}
}
