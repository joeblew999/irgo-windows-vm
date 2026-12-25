# For agents

`utm-vm` makes and drives VMs in UTM. [README.md](README.md) is the only
documentation; keep it one short page.

- Check with `mise run go:check` and `mise run go:lint`.
- Prove a change to VM code on a throwaway VM: `vm-create -vm <name>`,
  `app-create -vm <name> <exe>`, `vm-delete -vm <name> -force`.
- Never start, stop or delete `windows-golden`. Never use `windows-test`
  without being asked: it is the owner's.
- Changing the answer file, the plist template or the scripts in
  `internal/utmvm/assets` needs a real Windows install to prove.
- `irgo-drop` is the name of the file share inside existing Windows images.
  Renaming it makes every push slow.
- Add nothing the README's table does not need.
