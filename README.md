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
utm-vm vm-create -install                      # make the Windows VM
utm-vm app-create your.exe                     # run a program in it and see its output
utm-vm vm-delete -vm windows-test -force       # delete it; vm-create makes a clean one
```

The first install takes about 45 minutes, unattended. After you save it as a
[master copy](docs/guides/using.md#the-golden-image), a new VM takes under a minute.

## In UTM

| VM | What it is |
|---|---|
| `windows-test` | Your Windows. Use it, break it, delete it. |
| `windows-golden` | The master copy new VMs are made from. Don't start it. |

Each running Windows VM needs its own Windows 11 Pro licence.

[Documentation](docs/README.md) · [Use it from an AI agent](docs/guides/agents.md) · [Linux VMs](docs/guides/using.md#a-linux-vm) · [MIT](LICENSE)
