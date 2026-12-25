package main

// These tests check that the markdown and the binary agree: every command the
// docs name exists, every command is documented, and every exit code is
// explained.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/joeblew999/utm-vm/internal/command"
)

// docCommand matches a command named after the tool in prose: `utm-vm foo`.
var docCommand = regexp.MustCompile(`utm-vm ([a-z][a-z-]*)`)

// notCommands are words that follow "utm-vm" without naming a command.
// Every entry is a hole in the check, so each is justified.
var notCommands = map[string]bool{
	"https": true, // brew tap joeblew999/utm-vm https://...
	// `go list -deps ./cmd/utm-vm` — a package path, not an invocation.
	"cmd": true,
	// Release artefacts: utm-vm-darwin-arm64. The regexp stops at the
	// hyphen, so these arrive as "darwin".
	"darwin": true,
}

// repoRoot is two directories up from cmd/utm-vm.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("cannot find the repository root from the test's directory: %v", err)
	}
	return root
}

// markdownFiles is the documentation, which is one page.
func markdownFiles(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"README.md": string(b)}
}

// TestDocsNameOnlyRealCommands: everything the docs tell a reader to run must
// exist.
//
// Negative control: renaming `iso-create` to `iso-make` in README.md fails
// this and names the file.
func TestDocsNameOnlyRealCommands(t *testing.T) {
	for name, body := range markdownFiles(t) {
		for _, m := range docCommand.FindAllStringSubmatch(body, -1) {
			word := m[1]
			if notCommands[word] {
				continue
			}
			if _, ok := find(word); !ok {
				t.Errorf("%s names `utm-vm %s`, which is not a command", name, word)
			}
		}
	}
}

// TestEveryCommandIsDocumented: every command is mentioned somewhere, as an
// invocation or as `name` in prose.
//
// Negative control: deleting every mention of `vm-screen` from the markdown
// fails this.
func TestEveryCommandIsDocumented(t *testing.T) {
	files := markdownFiles(t)
	for _, c := range commands {
		documented := false
		for _, body := range files {
			if strings.Contains(body, "utm-vm "+c.Name) || strings.Contains(body, "`"+c.Name+"`") {
				documented = true
				break
			}
		}
		if !documented {
			t.Errorf("%s is a command and no markdown file mentions it", c.Name)
		}
	}
}

// exitCodeDoc holds the exit-code table.
const exitCodeDoc = "README.md"

// exitCodeHeading opens the section the table is read from.
const exitCodeHeading = "## Exit codes"

// exitCodeSection returns body from exitCodeHeading up to the next level-two
// heading, or "" if the heading is missing.
func exitCodeSection(body string) string {
	i := strings.Index(body, exitCodeHeading+"\n")
	if i < 0 {
		return ""
	}
	rest := body[i+len(exitCodeHeading)+1:]
	if j := strings.Index(rest, "\n## "); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// exitRow matches a row of the exit-code table in the markdown: | **4** | ... |
var exitRow = regexp.MustCompile(`\|\s*\*\*(\d)\*\*\s*\|`)

// TestDocsNameEveryExitCode: the table in exitCodeDoc documents exactly the
// codes package command declares.
//
// Negative control: adding a seventh code to command.Outcomes fails this until
// the table documents it; deleting the **4** row fails it too.
func TestDocsNameEveryExitCode(t *testing.T) {
	body, ok := markdownFiles(t)[exitCodeDoc]
	if !ok {
		t.Fatalf("%s not found", exitCodeDoc)
	}
	section := exitCodeSection(body)
	if section == "" {
		t.Fatalf("%s has no %q section", exitCodeDoc, exitCodeHeading)
	}
	documented := map[string]bool{}
	for _, m := range exitRow.FindAllStringSubmatch(section, -1) {
		documented[m[1]] = true
	}
	if len(documented) == 0 {
		t.Fatalf("%s documents no exit codes; this test would pass vacuously", exitCodeDoc)
	}

	declared := map[string]bool{}
	for _, o := range command.Outcomes {
		declared[strconv.Itoa(int(o.Code))] = true
		if !documented[strconv.Itoa(int(o.Code))] {
			t.Errorf("exit code %d (%s) is declared but %s does not document it — "+
				"a caller cannot act on a code nothing explains", o.Code, o.Name, exitCodeDoc)
		}
	}
	for code := range documented {
		if !declared[code] {
			t.Errorf("%s documents exit code %s, which package command does not declare", exitCodeDoc, code)
		}
	}
}
