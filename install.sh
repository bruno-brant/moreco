#!/bin/sh
# Install moreco from its GitHub releases (Linux and macOS):
#
#   curl -fsSL https://raw.githubusercontent.com/bruno-brant/moreco/main/install.sh | sh
#
# Environment variables:
#   MORECO_VERSION      version to install, e.g. v0.1.0 (default: the latest)
#   MORECO_INSTALL_DIR  where to put the binary (default: ~/.local/bin)
#   MORECO_NO_MODIFY_PATH=1  never edit a shell startup file
#
# Downloads the archive for this OS and CPU, checks it against the release's
# checksums.txt, installs the binary, and if the directory isn't on PATH yet,
# adds it to your shell's startup file.

set -eu

repo="bruno-brant/moreco"

say() { printf 'moreco-install: %s\n' "$*" >&2; }
die() { say "error: $*"; exit 1; }

# Wrap everything in a function so that a download cut short by the pipe
# into sh can't run half a script.
main() {
	# final_url prints where a URL redirects to, following every redirect.
	if command -v curl >/dev/null 2>&1; then
		fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
		final_url() { curl -fsSL --retry 3 -o /dev/null -w '%{url_effective}' "$1"; }
	elif command -v wget >/dev/null 2>&1; then
		fetch() { wget -q -O "$2" "$1"; }
		final_url() {
			wget -q -S -O /dev/null "$1" 2>&1 |
				sed -n 's/^ *[Ll]ocation: *\([^ ]*\).*$/\1/p' | tr -d '\r' | tail -n 1
		}
	else
		die "need curl or wget"
	fi

	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "unsupported OS $(uname -s); on Windows use install.ps1" ;;
	esac

	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "unsupported CPU $(uname -m); build from source: go install github.com/$repo/cmd/moreco@latest" ;;
	esac
	# An x86_64 shell under Rosetta on Apple silicon: install the native binary.
	if [ "$os" = darwin ] && [ "$arch" = amd64 ] &&
		[ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
		arch=arm64
	fi

	version="${MORECO_VERSION:-}"
	if [ -z "$version" ]; then
		# github.com/OWNER/REPO/releases/latest redirects to .../releases/tag/vX.Y.Z.
		# (GitHub's API would say too, but it allows only 60 requests an hour
		# per IP address without a token, which offices and CI runners share.)
		latest="$(final_url "https://github.com/$repo/releases/latest" || true)"
		case "$latest" in
		*/releases/tag/*) version="${latest##*/}" ;;
		*) die "couldn't find the latest release of $repo" ;;
		esac
	fi
	case "$version" in v*) ;; *) version="v$version" ;; esac

	archive="moreco_${version#v}_${os}_${arch}.tar.gz"
	base="https://github.com/$repo/releases/download/$version"

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT INT TERM

	say "downloading moreco $version ($os/$arch)"
	fetch "$base/$archive" "$tmp/$archive" || die "download failed: $base/$archive"
	fetch "$base/checksums.txt" "$tmp/checksums.txt" || die "download failed: $base/checksums.txt"

	want="$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")"
	[ -n "$want" ] || die "$archive is not in checksums.txt"
	if command -v sha256sum >/dev/null 2>&1; then
		got="$(sha256sum "$tmp/$archive" | awk '{ print $1 }')"
	else
		got="$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')"
	fi
	[ "$want" = "$got" ] || die "checksum mismatch for $archive"

	tar -xzf "$tmp/$archive" -C "$tmp" moreco

	dir="${MORECO_INSTALL_DIR:-$HOME/.local/bin}"
	mkdir -p "$dir"
	# Install via a temporary name and rename, so a running moreco isn't hit.
	cp "$tmp/moreco" "$dir/.moreco.new"
	chmod 755 "$dir/.moreco.new"
	mv -f "$dir/.moreco.new" "$dir/moreco"
	say "installed $dir/moreco"

	case ":$PATH:" in
	*":$dir:"*) ;;
	*) add_to_path "$dir" ;;
	esac

	"$dir/moreco" version >&2 || true
}

# add_to_path appends a line putting $1 on PATH to the user's shell startup
# file, once.
add_to_path() {
	dir="$1"
	if [ "${MORECO_NO_MODIFY_PATH:-}" = 1 ]; then
		say "$dir is not on your PATH; add it to use moreco"
		return
	fi

	shell="$(basename "${SHELL:-sh}")"
	case "$shell" in
	zsh)
		rc="${ZDOTDIR:-$HOME}/.zshrc"
		line="export PATH=\"$dir:\$PATH\""
		;;
	bash)
		# macOS terminals start login shells, which read .bash_profile.
		if [ "$(uname -s)" = Darwin ]; then rc="$HOME/.bash_profile"; else rc="$HOME/.bashrc"; fi
		line="export PATH=\"$dir:\$PATH\""
		;;
	fish)
		rc="${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/moreco.fish"
		line="fish_add_path \"$dir\""
		;;
	*)
		rc="$HOME/.profile"
		line="export PATH=\"$dir:\$PATH\""
		;;
	esac

	if [ -f "$rc" ] && grep -qF "$line" "$rc"; then
		say "$dir is already added to PATH in $rc"
	else
		mkdir -p "$(dirname "$rc")"
		printf '\n# Added by the moreco installer\n%s\n' "$line" >>"$rc"
		say "added $dir to PATH in $rc"
	fi
	say "open a new terminal, or run: $line"
}

main "$@"
