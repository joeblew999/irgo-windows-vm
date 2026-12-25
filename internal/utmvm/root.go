package utmvm

// The few things all three stages share: where everything lives, and how to
// print a path or a byte count.
//
// Deliberately small. Anything that belongs to one stage lives with that stage;
// this is only what iso, vm and run all genuinely need, and doctor is the table
// that reports on them rather than the drawer they get stuffed into.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// HumanBytes formats a byte count the way the rest of the CLI does.
func HumanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	case n == 0:
		return "—"
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// Home shortens a path for display, so the inventory is readable rather than
// three lines of container path per row.
func Home(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || runtime.GOOS == "windows" {
		return p
	}
	if strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

// lookPath resolves a tool on PATH, or returns a name that will read as
// missing. An empty Path would stat the working directory and report present,
// which is the wrong answer stated confidently.
func lookPath(name string) string {
	t := ISOTool{Name: name}
	if !t.resolve() {
		return filepath.Join("(not on PATH)", name)
	}
	p := t.Path
	// Resolve symlinks: package-manager bin dirs are link farms, and the interesting
	// answer is which install it actually points at.
	if real, rErr := filepath.EvalSymlinks(p); rErr == nil {
		return real
	}
	return p
}

// FreeBytes is the space available to this user on the filesystem holding path.
func FreeBytes(path string) (int64, error) {
	// Walk up until something exists: the directory being asked about is often
	// the one about to be created.
	probe := path
	for {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return 0, fmt.Errorf("utmvm: no existing parent of %s", path)
		}
		probe = parent
	}
	return statfsAvailable(probe)
}

// appRoot is the one directory this tool owns. vm, iso and run each hang their
// own locations off it, so there is a single answer to "where does anything
// go" without any of the three owning the others' paths.
// Root is where everything this tool keeps lives: media, staged binaries, logs,
// screenshots and jobs.
//
// Exported so package job can put its records under the same root rather than
// inventing a second place for things to live. One place, fixed, nothing to
// configure — a second answer to "where does it go" is the drift this project
// keeps removing.
func Root() string { return appRoot() }

func appRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	root := filepath.Join(home, "Library", "Application Support", "utm-vm")
	moveOldRoot(filepath.Join(home, "Library", "Application Support", oldRootName), root)
	return root
}

// oldRootName is the data folder's name until 25 Dec 2026, when the tool was
// renamed. It holds the VM records, the golden image's manifest and the ISO.
const oldRootName = "irgo-winvm"

// moveOldRoot moves the old data folder to the new name, once: only when the
// new one does not exist. A failed rename leaves the old one whole.
func moveOldRoot(old, root string) {
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		return
	}
	if _, err := os.Stat(old); err != nil {
		return
	}
	if err := os.Rename(old, root); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "could not move %s to %s: %v\n", Home(old), Home(root), err)
	}
}

// SiteURL is the published documentation, ending in a slash. Messages point
// there rather than at docs/ paths, which mean nothing to someone who has the
// release binary and no checkout.
const SiteURL = "https://joeblew999.github.io/utm-vm/"

// RepoURL is the source repository, for what needs a checkout.
const RepoURL = "https://github.com/joeblew999/utm-vm"

// ThreatModelURL is what to read before serving MCP over HTTP.
const ThreatModelURL = SiteURL + "threat-model.html"
