package utmvm

// Seeing the guest's screen.
//
// The one thing that answers "what is it actually doing" when a VM is stuck.
// A boot that fails leaves a UEFI prompt nobody sees, and an install that
// stalls looks identical to one that is working — from the host there is no
// difference until you look.

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//

// Screenshot captures a VM's display window to a PNG.
//
// This is the only reliable way to see inside a guest that has no working guest
// agent — which is every guest until the tools are installed, and any guest
// that is still in the UEFI shell or mid-install.
//
// The naive approach does not work. Plain `screencapture` grabs whichever Space
// is frontmost, so it returns the developer's editor; `osascript` activation
// does not switch Spaces; and the accessibility API refuses to enumerate UTM's
// windows without a permission a CLI cannot grant itself. Capturing by window
// ID has none of those problems, and does not steal focus.
func Screenshot(vmName, outPath string) error {
	id, err := windowID(vmName)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	// -x silences the shutter, -o omits the window shadow.
	out, err := exec.Command("screencapture", "-x", "-o", "-l", strconv.Itoa(id), outPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("capturing window %d: %w: %s", id, err, strings.TrimSpace(string(out)))
	}
	st, err := os.Stat(outPath)
	if err != nil {
		return fmt.Errorf("capture produced no file: %w", err)
	}
	if st.Size() == 0 {
		return fmt.Errorf("capture produced an empty file; the VM window may have closed")
	}
	return nil
}

// windowID finds the CoreGraphics window ID for a VM's display window.
//
// The list comes from utmWindows (CGWindowList through purego). It used to
// compile a Swift helper on every call, which needed the Xcode command line
// tools; a Mac without them could not take a screenshot.
func windowID(vmName string) (int, error) {
	wins, err := utmWindows()
	if err != nil {
		return 0, fmt.Errorf("listing UTM windows: %w", err)
	}
	var titles []string
	for _, w := range wins {
		titles = append(titles, w.title)
		if strings.EqualFold(w.title, vmName) {
			return w.id, nil
		}
	}
	// UTM's main window is always present; a missing VM window means the display
	// was never opened, which is what `utmctl start` does. Say so, because the
	// symptom otherwise looks like the VM being absent.
	return 0, fmt.Errorf("no UTM window titled %q (found: %s).\n"+
		"A VM started with `utmctl start` has no display window — use `utm-vm vm`, "+
		"which starts it through UTM so a window exists", vmName, strings.Join(titles, ", "))
}

// Runtime screenshots: one per stage, so a run leaves a visual record.
//
// These are NOT the committed ones in docs/screens. Those are evidence chosen
// for documentation; these are every stage of every run, throwaway, and there
// will be hundreds. Mixing them means the repository fills with noise and the
// evidence gets lost in it.

const (
	// shotDirName is where runtime screenshots go, under the tool's own root
	// rather than in the repository.
	shotDirName = "shots"

	// shotSettle is how long to wait before the shot. A stage that has just
	// pressed a key has not finished drawing the result of it.
	shotSettle = 2 * time.Second
)

// ShotDir is where runtime screenshots are written.
func ShotDir() string { return filepath.Join(appRoot(), shotDirName) }

// shotName matches what Shot writes: <vm>-<YYYYMMDD>-<HHMMSS>-<stage>.png.
//
// The stage is everything after the timestamp, so one containing a dash —
// running-no-agent, booting-1 — survives intact.
var shotName = regexp.MustCompile(`-\d{8}-\d{6}-(.+)\.png$`)

// Shot photographs a VM at a named point in a run and returns the path.
//
// Errors are returned, never fatal to the caller: failing to photograph a boot
// is not a reason to abandon it. The path comes back so the CLI can print it
// while the stage is still on screen, which is the whole point — a stuck boot
// is invisible from the host, and "here is what it looks like right now" is the
// only answer.
func Shot(vmRef, stage string) (string, error) {
	// Resolved to the display name, because UTM titles the window with the name
	// and callers hold a UUID. Every screenshot during an install silently
	// failed on this: RunInstall works in UUIDs, windowID matches on the title,
	// and the error was being discarded by the caller.
	vmName := vmRef
	if e, err := Find(vmRef); err == nil {
		vmName = e.Name
	}
	if err := os.MkdirAll(ShotDir(), 0o755); err != nil {
		return "", err
	}
	// Ordered by run, then by stage: a directory listing reads as the sequence
	// that happened, which is what somebody looking at a failure wants.
	name := fmt.Sprintf("%s-%s-%s.png", vmName, time.Now().Format("20060102-150405"), stage)
	out := filepath.Join(ShotDir(), name)
	time.Sleep(shotSettle)
	if err := Screenshot(vmName, out); err != nil {
		return "", err
	}
	return out, nil
}
