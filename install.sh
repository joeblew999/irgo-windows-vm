#!/bin/sh
# Install utm-vm from a GitHub release, checked against its SHA256SUMS.
#
#   curl -fsSL https://raw.githubusercontent.com/joeblew999/utm-vm/main/install.sh | sh
#
# Settings, all optional, from the environment:
#   UTM_VM_VERSION  a tag such as v0.5.0 (default: the latest release)
#   UTM_VM_DIR      where to put it (default: ~/.local/bin)
#   UTM_VM_BASE     where the release files are (default: GitHub; the
#                       snapshot test points it at a local dist/)
#
# It refuses anything but macOS, and a binary whose SHA-256 is not the one
# SHA256SUMS names. Nothing is run as root.
set -eu

repo=joeblew999/utm-vm
version=${UTM_VM_VERSION:-latest}
dir=${UTM_VM_DIR:-$HOME/.local/bin}

say() { printf 'utm-vm install: %s\n' "$*"; }
die() { printf 'utm-vm install: %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = Darwin ] || die "macOS only: it drives UTM, which runs only on a Mac (this is $(uname -s))"
case "$(uname -m)" in
  arm64) arch=arm64 ;;
  x86_64) arch=amd64 ;;
  *) die "no build for $(uname -m)" ;;
esac
asset=utm-vm-darwin-$arch

if [ -n "${UTM_VM_BASE:-}" ]; then
  base=$UTM_VM_BASE
elif [ "$version" = latest ]; then
  base=https://github.com/$repo/releases/latest/download
else
  base=https://github.com/$repo/releases/download/$version
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

say "downloading $asset and SHA256SUMS from $base"
curl -fsSL -o "$tmp/$asset" "$base/$asset" || die "could not download $base/$asset"
curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" || die "could not download $base/SHA256SUMS"

want=$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
[ -n "$want" ] || die "SHA256SUMS names no $asset"
got=$(shasum -a 256 "$tmp/$asset" | awk '{ print $1 }')
[ "$got" = "$want" ] || die "$asset has SHA-256 $got, and SHA256SUMS says $want: not installing it"
say "SHA-256 verified: $got"

chmod +x "$tmp/$asset"
# curl sets no quarantine flag, but a copy fetched by a browser into the same
# place would have one, and Gatekeeper then refuses the unsigned binary.
xattr -d com.apple.quarantine "$tmp/$asset" 2>/dev/null || true

mkdir -p "$dir"
mv -f "$tmp/$asset" "$dir/utm-vm"
say "installed $("$dir/utm-vm" version) at $dir/utm-vm"

case ":$PATH:" in
  *":$dir:"*) ;;
  *) say "$dir is not on your PATH; add it, e.g.: echo 'export PATH=\"$dir:\$PATH\"' >> ~/.zshrc" ;;
esac
say "next: utm-vm doctor"
