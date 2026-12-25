package utmvm

import (
	"bytes"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
)

// Putting a binary on a VM and starting it.

// appWindowDraw is how long a just-launched GUI app is given before it is
// photographed. A scheduled task returns as soon as it has started the process,
// which is well before the process has a window, and a picture taken then shows
// the desktop it was about to cover.
const appWindowDraw = 6 * time.Second

// AppOptions configures AppCreate. The zero value is a headless run with the default
// timeout, which is what almost every caller wants.
type AppOptions struct {
	Args []string
	GUI  bool // run in the logged-in user's desktop session
	User string

	// Detach returns as soon as the program is running instead of waiting for
	// it to exit, and so collects no output or exit code.
	//
	// For a program that is not supposed to exit. A window you are meant to
	// click things in never finishes, so waiting for it can only end in the
	// timeout — several minutes of a command that has printed nothing, which is
	// indistinguishable from a hang and was reported as one.
	Detach bool

	Timeout time.Duration

	// Say receives progress. Without it every one of these commands is silent
	// from the push until the guest program exits, which for anything slow is a
	// terminal that looks dead.
	Say func(string, ...any)
}

// says returns o.Say or a no-op, so call sites need no nil check.
func (o AppOptions) says() func(string, ...any) {
	if o.Say == nil {
		return func(string, ...any) {}
	}
	return o.Say
}

// AppCreate pushes a binary into the guest and runs it there.
//
// This is the inner loop the whole tool exists for: build on the Mac, run on
// Windows, read the output back. ONE entry point, because there used to be
// four — RunLocalBinary, RunLocalBinaryInteractive, appExec, RunInteractive
// — differing only in where the binary landed and which session ran it, and a
// caller had to know which of the four to pick.
//
// GUI is the whole distinction. The guest agent runs as NT AUTHORITY\SYSTEM in
// session 0, which has no window station, so anything that opens a window fails
// there. GUI routes through a scheduled task in the logged-in user's session
// instead, which has a desktop.
func AppCreate(vmRef, localPath string, o AppOptions) (AppResult, error) {
	say := o.says()
	if o.GUI {
		// Before pushing: a -gui launch with nobody logged in never runs and
		// would wait the whole timeout.
		if err := requireDesktopSession(vmRef, o.User, say); err != nil {
			return AppResult{}, err
		}
	}
	dir := guestTemp
	if o.GUI {
		// Public, not Windows\Temp: the interactive user must be able to execute it.
		dir = guestPublic
	}
	guestPath := dir + `\` + path.Base(strings.ReplaceAll(localPath, `\`, "/"))
	say("pushing %s to %s", path.Base(strings.ReplaceAll(localPath, `\`, "/")), guestPath)
	if err := Push(vmRef, localPath, guestPath, say); err != nil {
		return AppResult{}, err
	}
	if o.GUI {
		say("launching in %s's desktop session", o.User)
		return appExecInteractive(vmRef, guestPath, o.Args, o.User, o.Timeout, o.Detach, say)
	}
	say("running it")
	return appExec(vmRef, append([]string{guestPath}, o.Args...), o.Timeout, say)
}

// waitForGuest blocks until the guest command writes its exit-code file.
//
// Shared by both paths, and it says so as it waits. Neither said anything: from
// the launch to the program's exit the command printed nothing, so a run that
// was working and a run that was wedged looked identical for as long as the
// timeout allowed — up to ten minutes of dead terminal.
func waitForGuest(vmRef, rcFile string, timeout time.Duration, say func(string, ...any)) ([]byte, error) {
	start := time.Now()
	deadline := start.Add(timeout)
	// Only every few polls: a line every 3 seconds is its own kind of noise.
	const announceEvery = 15 * time.Second
	nextSay := start.Add(announceEvery)
	// Starts fast and backs off to 3 s. A flat 3 s meant every guest command,
	// however quick, cost at least 3 s — and a push now runs one (the expand)
	// before the program's own run. A pull is ~0.2 s, so early polls are cheap.
	interval := 250 * time.Millisecond
	for {
		raw, perr := Pull(vmRef, rcFile)
		if perr == nil && len(bytes.TrimSpace(raw)) > 0 {
			return raw, nil
		}
		now := time.Now()
		if now.After(deadline) {
			return nil, fmt.Errorf("guest command did not finish within %s", timeout)
		}
		if now.After(nextSay) {
			say("still running (%s of %s)", now.Sub(start).Round(time.Second), timeout)
			nextSay = now.Add(announceEvery)
		}
		time.Sleep(interval)
		if interval *= 2; interval > 3*time.Second { // the package has its own int min
			interval = 3 * time.Second
		}
	}
}

// RunInteractive runs a command in the guest's interactive desktop session.
//
// Necessary for anything with a window. The QEMU guest agent runs as
// NT AUTHORITY\SYSTEM in session 0, which has no window station — a GUI app
// launched through it fails at the point it tries to create one. glaze reports
// this as "webview2: environment/controller creation failed", which reads like a
// missing WebView2 runtime and is not: the runtime was present and healthy
// (151.0.4129.78) while the failure persisted.
//
// A scheduled task with /it runs as the logged-in user in their session, which
// has a desktop. The auto-login the answer file configures is what guarantees
// such a session exists.
func appExecInteractive(vmRef, guestExe string, args []string, user string, timeout time.Duration, detach bool, say func(string, ...any)) (AppResult, error) {
	var res AppResult
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	task := "utmvm" + stamp
	inner := guestPublic + `\utmvm-i-` + stamp + `.bat`
	outFile := guestPublic + `\utmvm-io-` + stamp + `.txt`
	rcFile := guestPublic + `\utmvm-ir-` + stamp + `.txt`

	// The task runs this; it captures output and exit code the same way the
	// headless path does.
	inner_script := batchFile(append([]string{guestExe}, args...), outFile, rcFile)
	if err := pushScript(vmRef, inner, inner_script); err != nil {
		return res, err
	}

	vm := Named(vmRef)
	// /it is the whole point: interactive, in the user's session.
	// No password parameter: /it means interactive-only, which stores none, and
	// supplying one makes schtasks register the task but fail to run it with
	// "ERROR: Element not found" — which reads like a missing session even when
	// the user is logged in. The old signature took a pass and discarded it.
	// user goes through quoteForCmd, which exists in this file for exactly this
	// and was not used here: an account name with a space broke the command, and
	// one containing & or > was injection into a batch file running in the guest.
	//
	// The schtasks line goes through a pushed batch file for the same reason the
	// command itself does: it contains quotes, and cmd.exe applies its own
	// quote-stripping to a quoted string passed through exec, so the line
	// silently fails.
	launcher := "@echo off\r\n" +
		"schtasks /delete /tn " + task + " /f >nul 2>&1\r\n" +
		"schtasks /create /tn " + task + " /tr " + quoteForCmd([]string{"cmd /c " + inner}) +
		" /sc once /st 23:59 /ru " + quoteForCmd([]string{user}) + " /it /f\r\n" +
		"schtasks /run /tn " + task + "\r\n"
	launcherGuest := guestPublic + `\utmvm-l-` + stamp + `.bat`
	if perr := pushScript(vmRef, launcherGuest, launcher); perr != nil {
		return res, perr
	}
	if _, xerr := vm.Exec("cmd.exe", "/c", launcherGuest); xerr != nil {
		return res, fmt.Errorf("launching interactive task: %w", xerr)
	}

	// Detached: it is up, and that is the whole result. Waiting for a window to
	// close would mean waiting for a person, and the timeout would fire first.
	if detach {
		// Photographed, like every other stage. This was the one place the tool
		// did something and left no picture of it, and it is the place that
		// needs one most: the command returns while a window is open on a
		// desktop nobody is looking at, and its own advice was to go and run
		// vm-screen by hand.
		//
		// After a pause, because a window that has just been launched has not
		// finished drawing, and a shot of an empty desktop proves nothing.
		time.Sleep(appWindowDraw)
		if p, sErr := Shot(vmRef, "app-running"); sErr == nil {
			say("   %s", Home(p))
		}
		say("it is running on the guest's desktop; this command is done")
		return res, nil
	}

	rcRaw, werr := waitForGuest(vmRef, rcFile, timeout, say)
	if werr != nil {
		_, _ = vm.Exec("cmd.exe", "/c", "schtasks /delete /tn "+task+" /f")
		return res, werr
	}
	// Both checked. Swallowing these meant a failed pull or an unparsable exit
	// code returned AppResult{Stdout: "", ExitCode: 0} with err == nil — a suite
	// that ran nothing, indistinguishable from a suite that passed. Everything
	// used to verify this VM works runs through here, so it must not lie.
	out, perr := Pull(vmRef, outFile)
	if perr != nil {
		return res, fmt.Errorf("reading command output from %s: %w", vmRef, perr)
	}
	res.Stdout = string(bytes.TrimRight(out, "\r\n"))

	n, cerr := strconv.Atoi(strings.TrimSpace(string(rcRaw)))
	if cerr != nil {
		return res, fmt.Errorf("unreadable exit code %q from %s: %w", string(rcRaw), vmRef, cerr)
	}
	res.ExitCode = n
	_, _ = vm.Exec("cmd.exe", "/c", "schtasks /delete /tn "+task+" /f")
	_, _ = vm.Exec("cmd.exe", "/c", "del /q "+inner+" "+outFile+" "+rcFile+" "+launcherGuest)
	return res, nil
}
