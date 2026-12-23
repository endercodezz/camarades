#!/bin/sh
# Connects OpenCode to a Camarades gateway, or disconnects it.
#   curl -fsSL https://GATEWAY/connect/opencode.sh | sh -s -- https://GATEWAY CODE
#   curl -fsSL https://GATEWAY/connect/opencode.sh | sh -s -- remove
# It adds the gateway to the user's OpenCode configuration, keeps everything
# else in the file, saves a copy first and stores the key in a private file.
set -eu

stop() { printf '%s\n' "$*" >&2; exit 1; }

# edit MODE SECTION CONFIG BLOCK: prints the changed JSONC text. OpenCode 1
# keeps providers in "provider", OpenCode 2 in "providers". Exit 1: nothing to
# find or remove; exit 2: the file is not a configuration we can edit safely.
# BINMODE keeps CRLF in Git for Windows; other awks ignore it.
edit() {
	LC_ALL=C awk -v BINMODE=3 -v mode="$1" -v section="$2" -v blockfile="$4" '
	function bad() { failed = 1; exit 2 }
	function put(t, p, l) { n++; tok[n] = t; pos[n] = p; len[n] = l }
	{ text = text $0 "\n" }
	END {
		if (failed) exit 2
		while ((getline line < blockfile) > 0) block = block line
		size = length(text); i = 1
		if (substr(text, 1, 3) == "\357\273\277") i = 4
		while (i <= size) {
			c = substr(text, i, 1)
			if (c == " " || c == "\t" || c == "\r" || c == "\n") { i++; continue }
			if (c == "/") {
				d = substr(text, i + 1, 1)
				if (d == "/") { while (i <= size && substr(text, i, 1) != "\n") i++; continue }
				if (d != "*") bad()
				e = index(substr(text, i + 2), "*/")
				if (!e) bad()
				i += e + 3; continue
			}
			if (index("{}[],:", c)) { put(c, i, 1); i++; continue }
			s = i
			if (c == "\"") {
				i++
				while ((d = substr(text, i, 1)) != "\"") {
					if (d == "\n" || i > size) bad()
					i += (d == "\\") ? 2 : 1
				}
				i++
			} else while (i <= size && substr(text, i, 1) !~ /[][ \t\r\n{},:"\/]/) i++
			put(substr(text, s, i - s), s, i - s)
		}
		if (n == 0 && mode == "add") {
			printf "{\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"%s\": {\n    \"camarades\": %s\n  }\n}\n", section, block
			exit 0
		}
		if (tok[1] != "{") bad()
		for (i = 1; i <= n; i++) {
			t = tok[i]
			if (depth == 0 && i > 1) bad()
			if (t == "{" || t == "[") { stack[++depth] = t; continue }
			if (t == "}" || t == "]") {
				if (stack[depth] != (t == "}" ? "{" : "[")) bad()
				if (--depth == 1) inside = 0
				if (entry && !last && depth == 2) last = i
				continue
			}
			if (tok[i + 1] != ":" || stack[depth] != "{") continue
			if (depth == 1 && t == "\"" section "\"") {
				if (open || tok[i + 2] != "{") bad()
				open = i + 2; inside = 1
			}
			if (depth == 2 && inside && t == "\"camarades\"") {
				if (entry) bad()
				entry = i
				if (tok[i + 2] != "{" && tok[i + 2] != "[") last = i + 2
			}
		}
		if (depth != 0) bad()
		if (mode == "find") exit !entry
		if (mode == "add") {
			if (entry) {
				from = pos[entry + 2]; to = pos[last] + len[last]; new = block
			} else if (open) {
				from = to = pos[open] + 1
				new = "\n    \"camarades\": " block (tok[open + 1] == "}" ? "\n  " : ",")
			} else {
				from = to = pos[1] + 1
				new = "\n  \"" section "\": {\n    \"camarades\": " block "\n  }" (tok[2] == "}" ? "\n" : ",")
			}
			printf "%s%s%s", substr(text, 1, from - 1), new, substr(text, to)
			exit 0
		}
		if (!entry) exit 1
		head = substr(text, 1, pos[entry] - 1); to = pos[last] + len[last]
		if (tok[last + 1] == ",") to = pos[last + 1] + 1
		else if (tok[entry - 1] == ",") {
			c = pos[entry - 1]
			head = substr(head, 1, c - 1) substr(head, c + 1)
		}
		sub(/\r?\n?[ \t]*$/, "", head)
		printf "%s%s", head, substr(text, to)
	}' "$3"
}

# find reports whether a configuration has the gateway in either section.
find() {
	seen=1
	for section in provider providers; do
		code=0
		edit find $section "$1" /dev/null >/dev/null || code=$?
		case $code in 0) seen=0 ;; 1) ;; *) return 2 ;; esac
	done
	return $seen
}

# choose finds the configuration file: one that already has the provider, else
# the file OpenCode reads last, else a new opencode.json.
choose() {
	file=
	for name in opencode.jsonc opencode.json config.json; do
		[ -f "$dir/$name" ] || continue
		state=0
		find "$dir/$name" || state=$?
		case $state in
		0) file="$dir/$name"; found=1; return ;;
		1) [ -n "$file" ] || file="$dir/$name" ;;
		*) [ -s "$dir/$name" ] || { [ -n "$file" ] || file="$dir/$name"; continue; }
			stop "Cannot read $dir/$name as an OpenCode configuration. Nothing was changed. Fix the file or use the manual setup in the panel." ;;
		esac
	done
	[ -n "$file" ] || file="$dir/opencode.json"
}

# save replaces the file in place, so links and permissions stay.
save() {
	if [ -f "$file" ]; then
		if cmp -s "$work/new" "$file"; then return; fi
		copy="$file.camarades-backup-$(date +%Y%m%d-%H%M%S)"
		cp -p "$file" "$copy"
		echo "Previous configuration: $copy"
	fi
	cat "$work/new" >"$file"
}

main() {
	[ $# -ge 1 ] || stop "Copy the whole command from the Camarades panel."
	: "${HOME:?}"
	dir="${XDG_CONFIG_HOME:-$HOME/.config}/opencode"
	secret="$HOME/.config/camarades/opencode.key"
	found=
	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
	trap 'exit 1' HUP INT TERM
	choose
	if [ "$1" = remove ]; then
		if [ -n "$found" ]; then
			cp "$file" "$work/new"
			for section in provider providers; do
				if edit remove $section "$work/new" /dev/null >"$work/step"; then mv "$work/step" "$work/new"; fi
			done
			save
		fi
		rm -f "$secret"
		echo "Camarades is disconnected from OpenCode."
		return
	fi
	[ $# -eq 2 ] || stop "Copy the whole command from the Camarades panel."
	umask 077
	code=0
	printf %s "$2" | curl -fsS --data-binary @- "$1/connect/exchange" >"$work/answer" || code=$?
	case $code in
	0) ;;
	22) stop "The setup code has expired or was already used. Create a new command in the panel." ;;
	*) stop "Cannot reach $1. Nothing was changed." ;;
	esac
	key=$(sed -n 1p "$work/answer")
	sed -n 2p "$work/answer" >"$work/provider"
	sed -n 3p "$work/answer" >"$work/providers"
	[ -s "$work/providers" ] || key=
	case $key in sk-cm-*) ;; *) stop "Unexpected answer from $1. Nothing was changed." ;; esac
	old=/dev/null
	[ ! -f "$file" ] || old="$file"
	edit add provider "$old" "$work/provider" >"$work/step"
	edit add providers "$work/step" "$work/providers" >"$work/new"
	mkdir -p "$dir" "${secret%/*}"
	rm -f "$secret"
	printf %s "$key" >"$secret"
	save
	echo "OpenCode is connected to $1"
	echo "Configuration: $file"
	if grep -q '"\(enabled\|disabled\)_providers"' "$file"; then
		echo "Note: this file limits providers. Make sure \"camarades\" is allowed."
	fi
	if command -v opencode >/dev/null 2>&1; then
		echo "Start opencode and choose a model with /models. Restart it if it is running."
	else
		echo "OpenCode is not installed yet: https://opencode.ai/docs"
	fi
}

main "$@"
