// Package command declares which commands irgo-winvm has and what each one is,
// but not what it does: the implementations are in package main.
//
// It is a separate package so the MCP server can import the list in-process.
// Everything else (the usage text, `irgo-winvm commands`, the site's flag
// reference, the docs check) reads it from the built binary.
package command

import (
	"fmt"
	"strings"
)

// Command is what a command is, without what it does.
type Command struct {
	Name    string
	Summary string

	// Undo names the command that reverses this one. Every make has one.
	Undo string

	// IsUndo marks a reversing command, which the usage prints beside the
	// command it undoes rather than in its own row.
	IsUndo bool

	// ReadOnly marks a command that changes nothing.
	ReadOnly bool

	// Destructive marks a command that removes something expensive to get
	// back, such as a 45-minute install or a 4.2 GB download. It requires
	// -force, which is never defaulted. Declared, not inferred from IsUndo,
	// because it is shipped to an agent as a claim about what is safe.
	Destructive bool

	// Locks is which mutation locks the command takes; zero means it changes
	// nothing on disk. Not simply !ReadOnly: `mcp` changes nothing itself.
	// The locks themselves are in internal/utmvm/lock.go.
	Locks Locks

	// Detach names the flag that makes this command long-running, or is
	// DetachAlways. With it, an MCP call starts a job and returns a handle
	// instead of blocking past every client's timeout. A flag rather than a
	// property of the command, because `iso-create` takes about 40 s
	// (docs/findings.md) and `-fetch` downloads 4.2 GB first.
	Detach string

	// MacOnly marks a command that drives UTM, which only macOS has. On
	// Linux and Windows it refuses before doing anything, and points at
	// `remote-submit`, which runs the same work on a Mac elsewhere.
	MacOnly bool

	// WindowsGuest marks a command that works only on a VM with Windows in
	// it: what it runs in the guest is a .exe, a batch file or PowerShell.
	// On a Linux VM it refuses before taking a lock, saying so.
	WindowsGuest bool

	// OverMCP is false for commands a connected client has no use for:
	// `commands`, `version` and `help` answer what the protocol already does.
	OverMCP bool
}

// Locks is a set of mutation locks.
type Locks uint8

const (
	// LockMachine guards what every VM shares: the media and the golden image.
	LockMachine Locks = 1 << iota
	// LockVM guards the one VM the command's -vm flag names.
	LockVM
	// LockStage guards the caller's part of bin/, the binaries it staged for
	// app-create.
	LockStage
	// LockEachVM is a command that takes each VM's lock itself, one at a time,
	// as it works through them (vm-reap), so it holds up no VM it is not
	// touching. The dispatcher takes nothing for it.
	LockEachVM
)

// Mutates reports whether c changes state on disk, which is whether it takes
// any lock.
func (c Command) Mutates() bool { return c.Locks != 0 }

// DetachAlways is Detach for a command with no quick form. It is not a flag
// and cannot be passed as one.
const DetachAlways = "(always)"

// All is every command, in the order the usage prints them. A command that is
// not here does not exist.
var All = []Command{
	{Name: "iso-create", Summary: "the Windows installer, from Microsoft with -fetch", Undo: "iso-delete", Locks: LockMachine, Detach: "-fetch", OverMCP: true},
	{Name: "vm-create", Summary: "a Windows VM, cloned from the golden image or -install; -os linux for Ubuntu", Undo: "vm-delete", Locks: LockVM, Detach: "-install", MacOnly: true, OverMCP: true},
	{Name: "app-create", Summary: "your .exe pushed into that VM and run, output back", Undo: "app-delete", Locks: LockVM, MacOnly: true, WindowsGuest: true, OverMCP: true},
	{Name: "app-upload", Summary: "stage a binary for app-create, from bytes over MCP", Undo: "app-delete", Locks: LockStage, MacOnly: true, OverMCP: true},
	// Sealing is many minutes even with nothing to decrypt, so it is always a
	// job over MCP.
	{Name: "vm-golden-create", Summary: "seal a disposable VM into the image vm-create clones for its system", Undo: "vm-golden-delete", Locks: LockMachine | LockVM, Detach: DetachAlways, MacOnly: true, OverMCP: true},
	// The golden image's private R2 cache. Gigabytes either way, so always a
	// job over MCP. An Undo with a flag names the command and the flag.
	{Name: "vm-golden-push", Summary: "upload the golden image to your private R2 bucket", Undo: "vm-golden-push -delete", Locks: LockMachine, Detach: DetachAlways, MacOnly: true, OverMCP: true},
	{Name: "vm-golden-pull", Summary: "pull the golden image from your private R2 bucket", Undo: "vm-golden-pull -delete", Locks: LockMachine, Detach: DetachAlways, MacOnly: true, OverMCP: true},
	// SSH into a VM the caller owns. The first run installs a Windows
	// capability, minutes; not a job, because the answer is the line it
	// prints, and status reports only whether a job is alive.
	{Name: "vm-ssh-create", Summary: "turn on SSH in the VM for your public key, and print the ssh line to use", Undo: "vm-ssh-delete", Locks: LockVM, MacOnly: true, OverMCP: true},
	// The remote job queue: from any OS, through the Worker, to a Mac running
	// serve. Nothing local changes, so no locks; the Mac's own commands take
	// theirs when it runs the job.
	// The keeper's mark on a VM: started again whenever it stops.
	{Name: "vm-keep-create", Summary: "mark a VM keep-running: the keeper starts it again whenever it stops", Undo: "vm-keep-delete", Locks: LockVM, MacOnly: true, OverMCP: true},
	// The keeper as a pitchfork daemon. No lock: the running keeper holds
	// its own, and these change pitchfork's config, not the tool's data.
	{Name: "keeper-create", Summary: "run the keeper under pitchfork, started at boot", Undo: "keeper-delete", MacOnly: true},
	{Name: "remote-submit", Summary: "from any OS: run your .exe on a fresh VM on a Mac elsewhere, result back", Undo: "remote-cancel", OverMCP: true},

	{Name: "iso-delete", Summary: "remove the installer", IsUndo: true, Locks: LockMachine, Destructive: true, OverMCP: true},
	{Name: "vm-delete", Summary: "remove the VM", IsUndo: true, Locks: LockVM, Destructive: true, MacOnly: true, OverMCP: true},
	{Name: "app-delete", Summary: "remove your .exe from the VM", IsUndo: true, Locks: LockVM | LockStage, Destructive: true, MacOnly: true, WindowsGuest: true, OverMCP: true},
	// Not destructive: what it removes comes back with one vm-ssh-create.
	{Name: "vm-ssh-delete", Summary: "turn SSH off in the VM again and remove every authorized key", IsUndo: true, Locks: LockVM, MacOnly: true, OverMCP: true},
	{Name: "vm-keep-delete", Summary: "clear the keep-running mark; the VM is left as it is", IsUndo: true, Locks: LockVM, MacOnly: true, OverMCP: true},
	{Name: "keeper-delete", Summary: "stop the keeper and take it out of pitchfork", IsUndo: true, MacOnly: true},
	{Name: "remote-cancel", Summary: "cancel a remote job: at once if queued, else its Mac stops it", IsUndo: true, OverMCP: true},
	{Name: "vm-golden-delete", Summary: "remove a golden image (-os: which)", IsUndo: true, Locks: LockMachine, Destructive: true, MacOnly: true, OverMCP: true},
	// Not an undo of one command: it removes whatever clones callers left
	// behind. Dry run unless -force, like every destructive command.
	{Name: "vm-reap", Summary: "remove clones idle past their lease; never windows-test or the golden image", Locks: LockEachVM, Destructive: true, MacOnly: true, OverMCP: true},
	// Takes the lock of each thing it removes, without waiting, as vm-reap
	// does; a busy one is kept. vm-create runs it on its way in.
	{Name: "prune", Summary: "remove screenshots, logs and staged binaries past their age or size bounds", Locks: LockEachVM, Destructive: true, OverMCP: true},

	{Name: "vm-screen", Summary: "photograph the VM, for when it is stuck", ReadOnly: true, MacOnly: true, OverMCP: true},
	{Name: "vm-repair", Summary: "fix an expired password and a stale WebView2 registration, as SYSTEM", Locks: LockVM, MacOnly: true, WindowsGuest: true, OverMCP: true},
	{Name: "doctor", Summary: "what is here, and where the log and screenshots are", ReadOnly: true, OverMCP: true},
	{Name: "capacity", Summary: "disk and memory: what each VM and the tool's data hold, by owner, and how many more VMs fit", ReadOnly: true, MacOnly: true, OverMCP: true},
	// report gathers what an issue needs, redacted, for pasting into one.
	{Name: "report", Summary: "a redacted, paste-ready diagnostic block for an issue: versions, doctor, the last errors, glaze", ReadOnly: true, OverMCP: true},
	{Name: "status", Summary: "every VM with its owner and last use, and long-running work: what is going, what finished", ReadOnly: true, OverMCP: true},
	// glaze-check and glaze-status work only in a checkout of this repository.
	// glaze-check takes no lock here: the Mac run touches no VM, and a lock
	// would block it for the whole of an install. -windows takes that VM's lock
	// itself, and takes a minute and a half or more, so over MCP it is a job.
	{Name: "glaze-check", Summary: "does glaze work? its conformance suite, here or -windows (needs the source checkout)", Detach: "-windows", WindowsGuest: true, OverMCP: true},
	{Name: "glaze-status", Summary: "the recorded glaze verdict and whether it still holds (needs the source checkout)", ReadOnly: true, OverMCP: true},
	// vm-check and vm-status work only in a checkout too: the suite is
	// examples/vmconformance. vm-check runs it in the VM, as SYSTEM and in the
	// desktop session, changing nothing there; a minute or two, so a job over
	// MCP.
	{Name: "vm-check", Summary: "does the VM have what this project relies on? run the VM suite in it, record every check", Locks: LockVM, Detach: DetachAlways, MacOnly: true, WindowsGuest: true, OverMCP: true},
	{Name: "vm-status", Summary: "the recorded VM verdicts, one per VM, and how far each still holds", ReadOnly: true, OverMCP: true},
	{Name: "remote-status", Summary: "a remote job's state and place in the queue; with the admin token and no id, every job", ReadOnly: true, OverMCP: true},
	{Name: "remote-logs", Summary: "what the Mac said while it ran a remote job", ReadOnly: true, OverMCP: true},
	{Name: "remote-result", Summary: "download a finished remote job's files: result.json, output, test2json, screenshots", OverMCP: true},
	{Name: "help", Summary: "the three steps explained, and what your .exe has to be", ReadOnly: true},
	{Name: "version", Summary: "what this binary is", ReadOnly: true},
	{Name: "commands", Summary: "one command name per line, for tooling", ReadOnly: true},
	{Name: "mcp", Summary: "serve these commands to an agent over MCP, on stdin and stdout"},
	// serve runs forever, so it is not an MCP tool; each job's steps are
	// this binary's own commands and take their own locks.
	// keeper runs forever, so it is not an MCP tool.
	{Name: "keeper", Summary: "on the Mac: keep it awake while VMs run, keep marked VMs running, write the VMs for claude-rig's report", MacOnly: true},
	{Name: "serve", Summary: "on the Mac: take remote jobs from the Worker, each on a fresh clone; connects out only", MacOnly: true},
}

// DetachedBy reports whether args include c's Detach flag, in any of the forms
// the flag package accepts (-install, -install=true), or c is DetachAlways.
func (c Command) DetachedBy(args []string) bool {
	switch c.Detach {
	case "":
		return false
	case DetachAlways:
		return true
	}
	for _, a := range args {
		if a == c.Detach || strings.HasPrefix(a, c.Detach+"=") {
			return true
		}
	}
	return false
}

// Find returns the command with the given name. Command-line aliases such as
// -h are not commands and are resolved by the caller.
func Find(name string) (Command, bool) {
	for _, c := range All {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

// UsageText is the list of commands a bare `irgo-winvm` prints, generated from
// All. The columns are sized from the list, so a long name does not push its
// own row out of line.
func UsageText() string {
	name, summary := 0, 0
	for _, c := range All {
		name = max(name, len(c.Name))
		if c.Undo != "" {
			summary = max(summary, len(c.Summary))
		}
	}
	var b strings.Builder
	b.WriteString("irgo-winvm — build a Go program on your Mac, run it on real Windows.\n\n")
	fmt.Fprintf(&b, "  %-*s %-*s %s\n", name, "MAKE", summary, "", "UNDO")
	for _, c := range All {
		if c.Undo == "" {
			continue
		}
		fmt.Fprintf(&b, "  %-*s %-*s %s\n", name, c.Name, summary, c.Summary, c.Undo)
	}
	b.WriteString("\n")
	for _, c := range All {
		if c.Undo != "" || c.IsUndo {
			continue
		}
		fmt.Fprintf(&b, "  %-*s %s\n", name, c.Name, c.Summary)
	}
	b.WriteString("\nNew here? Run `irgo-winvm doctor`: it says what to do next, in order.\n" +
		"`irgo-winvm help` explains the steps, and every command takes -h for its flags.\n")
	return b.String()
}
