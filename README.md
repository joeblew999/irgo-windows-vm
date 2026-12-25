# utm-vm

A standard Windows 11 on your Apple Silicon Mac, for testing anything.

It is plain Windows 11 Pro from Microsoft, running in [UTM](https://mac.getutm.app).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/joeblew999/utm-vm/main/install.sh | sh
```

## Use

```sh
utm-vm doctor                                  # what is set up, and what to do next
utm-vm vm-create                               # make the Windows VM, from the master copy
utm-vm app-create your.exe                     # run a program in it and see its output
utm-vm vm-screen                               # take a picture of its screen
utm-vm vm-ssh-create                           # turn on SSH, and print the line to connect
utm-vm vm-delete -vm windows-test -force       # delete it; vm-create makes a clean one
```

Add `-vm <name>` to work on another VM. `utm-vm <command> -h` lists a command's options.

## In UTM

| VM | What it is |
|---|---|
| `windows-test` | Your Windows. Use it, break it, delete it. |
| `windows-golden` | The master copy new VMs are made from. Don't start it. |

## The first time, with no master copy

```sh
utm-vm iso-create -fetch                       # get Windows from Microsoft (4.2 GB)
utm-vm vm-create -vm g1 -install               # install it: about 45 minutes, unattended
utm-vm vm-golden-create -vm g1                 # save it as the master copy
```

After that `vm-create` takes under a minute.

## Everything else

| Command | What it does |
|---|---|
| `vm-create -os linux -vm <name> -install` | make an Ubuntu VM instead, to reach over SSH |
| `vm-repair` | fix a VM whose windows won't open |
| `status` | list the VMs and any long-running work |
| `app-delete`, `vm-ssh-delete`, `iso-delete`, `vm-golden-delete` | undo the matching `-create` |
| `mcp` | let an AI agent use all this: `claude mcp add utm-vm -- utm-vm mcp` |
| `app-upload` | how an agent sends a program over MCP |
| `help`, `version`, `commands` | about the tool itself |

## Exit codes

| Code | Meaning |
|---|---|
| **0** | it worked |
| **1** | your program, or the command, failed |
| **2** | the command was typed wrongly |
| **3** | no such VM |
| **4** | Windows is not answering yet; try again |
| **5** | add `-force` to really delete |
| **6** | another command is busy with that VM; try again |
| **7** | not enough memory or disk for another VM |

Each running Windows VM needs its own Windows 11 Pro licence, and the licence
forbids giving the master copy to anyone else.

[MIT](LICENSE)
