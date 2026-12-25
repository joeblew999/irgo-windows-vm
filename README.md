# utm-vm

<https://github.com/joeblew999/utm-vm> · [Docs site](https://joeblew999.github.io/utm-vm/)

**A standard Windows 11 on your Mac, for testing anything.**

It is plain Windows 11 Pro (ARM64), downloaded from Microsoft and run in
[UTM](https://mac.getutm.app).

The command is `utm-vm`. It installs Windows with nobody at the keyboard,
makes a fresh copy in under a minute, and can run your program inside it and
bring back the output. It also makes Ubuntu Linux VMs to SSH into
(`vm-create -os linux`), and `utm-vm mcp` offers the same commands to an AI
agent.

Each running Windows VM needs its own Windows 11 Pro licence, and the image must
not be shared.

## The two VMs you see in UTM

| In UTM | What it is |
|---|---|
| **`windows-test`** | Your Windows 11. Open it, or let the commands use it. Safe to delete: a new one takes under a minute. |
| **`windows-golden`** | The master copy that `windows-test` is cloned from. Leave it stopped. |

To start again with a clean Windows:

```sh
utm-vm vm-delete -vm windows-test -force
utm-vm vm-create -vm windows-test
```

## Install

You need a Mac with Apple Silicon. UTM, the hypervisor, is installed for you if
it is missing.

```sh
curl -fsSL https://raw.githubusercontent.com/joeblew999/utm-vm/main/install.sh | sh
```

It installs the binary from the
[latest release](https://github.com/joeblew999/utm-vm/releases/latest)
as `~/.local/bin/utm-vm`, after checking it against the release's
`SHA256SUMS`. Homebrew, `go install` and a download by hand are in
[Getting started](docs/getting-started.md#install).

## Quick start

```sh
utm-vm doctor               # what is set up, and the next steps in order
utm-vm vm-create -install   # a Windows VM, installed unattended
utm-vm app-create your.exe  # run your program in it and print its output
```

- `doctor` lists every step left, with the command for each. Before the first
  VM that includes `utm-vm iso-create -fetch`, a 4.2 GB download of the
  Windows installer.
- The install is slow, but only once: about 45 minutes you don't need to watch.
  After that `app-create` takes seconds, and with a
  [golden image](docs/guides/using.md#the-golden-image) every new VM is a clone
  that answers in about 23 seconds.
- Every command is safe to repeat. If the work is already done, it says so and
  stops.

Your `.exe` is any build made with `GOOS=windows GOARCH=arm64 CGO_ENABLED=0`.

## For AI agents

```sh
claude mcp add utm-vm -- utm-vm mcp
```

Other clients, what each tool does, a typical session and the exit codes are in
the [MCP guide](https://joeblew999.github.io/utm-vm/mcp.html);
`utm-vm mcp -h` prints the essentials. Serving it over HTTP and filing
issues from another repository are in [For agents](docs/guides/agents.md).

## What you'll see

The tool takes these screenshots itself. Windows installing with nobody at the
keyboard:

![copying](docs/screens/vm/copying.png)

Windows ready to run your program:

![ready](docs/screens/vm/ready.png)

## Documentation

Every page, and what is what, is on the [docs home page](docs/README.md). To
start:

| page | read it to |
|---|---|
| [Getting started](docs/getting-started.md) | install it, make your first VM and run your first program |
| [Using it](docs/guides/using.md) | understand each command, the exit codes, the costs, Linux VMs and the golden image |
| [For agents](docs/guides/agents.md) | drive it from an AI agent, over MCP or HTTP, and file issues |
| [Command reference](https://joeblew999.github.io/utm-vm/reference.html) | look up every command and flag, captured from the binary |
| [Testing](docs/guides/testing.md) | find out whether glaze works on Windows, and drive a glaze app with real input |
| [Architecture](docs/concepts/architecture.md) | see how it is built, before you change it |
| [This repository](docs/contributing.md) | set up, run the checks, land a change, cut a release |
| [Findings](docs/findings.md) | see what has been measured, with dates and screenshots |
| [Upstream bugs](docs/reference/upstream.md) | see the bugs found in glaze, native and UTM, and their status |

The [Glaze status](docs/GLAZE-STATUS.md), [Known traps](docs/reference/traps.md),
[Roadmap](docs/roadmap.md) and [Threat model](docs/concepts/threat-model.md) are linked
from those pages.

MIT licensed. See [LICENSE](LICENSE).
