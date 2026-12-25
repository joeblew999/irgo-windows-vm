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

// intentDocs are the pages site/docsite.toml marks `intent = true`: they name
// commands that do not exist yet on purpose (a roadmap says what is next, and
// the threat model names what an attacker could call). Every other page
// states what is true now, so every other page is checked.
//
// Read from the site's config rather than listed again here. The config is
// read line by line, for its [[page]] blocks' src and intent keys, which is
// the only layout it uses; finding no intent page at all is a failure, so a
// layout change cannot quietly exempt nothing and check everything, or the
// reverse.
//
// Negative control (by hand, 1 Oct 2026): `utm-vm frobnicate` appended to
// docs/roadmap.md passes with its `intent = true` and fails without it.
func intentDocs(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "site", "docsite.toml"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	src, intent := "", false
	flush := func() {
		if intent && src != "" {
			out[src] = true
		}
		src, intent = "", false
	}
	for _, line := range strings.Split(string(b), "\n") {
		l := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(l, "["):
			flush()
		case strings.HasPrefix(l, "src = "):
			src, err = strconv.Unquote(strings.TrimPrefix(l, "src = "))
			if err != nil {
				t.Fatalf("site/docsite.toml: %q: %v", l, err)
			}
		case l == "intent = true":
			intent = true
		}
	}
	flush()
	if len(out) == 0 {
		t.Fatal("site/docsite.toml marks no page intent; its layout changed and this test would check every page")
	}
	return out
}

// markdownFiles returns every .md file at the repository root and anywhere
// under docs/ (the pages sit in section folders: docs/guides/, ...), keyed by
// path from the root, minus intentDocs.
func markdownFiles(t *testing.T) map[string]string {
	t.Helper()
	root := repoRoot(t)
	intent := intentDocs(t)
	out := map[string]string{}
	add := func(name string) {
		if !strings.HasSuffix(name, ".md") || intent[name] {
			return
		}
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(b)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			add(e.Name())
		}
	}
	err = filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		add(filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 5 {
		t.Fatalf("found %d markdown files; the docs moved and this test would pass vacuously", len(out))
	}
	return out
}

// TestDocsNameOnlyRealCommands: everything the docs tell a reader to run must
// exist. (docs/findings.md, then RESULTS.md, once named two commands the binary never had.)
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
const exitCodeDoc = "docs/guides/using.md"

// exitCodeHeading opens the section the table is read from. Only that section
// is read: another table in the same file has a `| CPUs | **4** |` row, which
// once satisfied the check for code 4 on its own (in docs/DEVELOPMENT.md, before
// the docs were split by audience; the VM table is still on this page).
const exitCodeHeading = "## What it exits with"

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
