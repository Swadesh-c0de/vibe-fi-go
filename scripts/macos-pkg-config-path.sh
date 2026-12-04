#!/bin/sh
set -eu

paths=${PKG_CONFIG_PATH:-}

if command -v brew >/dev/null 2>&1; then
    prefix=$(brew --prefix)
    if [ -d "$prefix/opt/mpv" ]; then
        # Keg-only dependencies such as libarchive have no metadata in the
        # shared Homebrew prefix. Include the installed dependency graph.
        dependencies=$(brew deps --installed mpv)
        while IFS= read -r formula; do
            [ -n "$formula" ] || continue
            for directory in "$prefix/opt/$formula/lib/pkgconfig" "$prefix/opt/$formula/share/pkgconfig"; do
                if [ -d "$directory" ]; then
                    paths=${paths:+$paths:}$directory
                fi
            done
        done <<EOF
mpv
$dependencies
EOF
    fi
fi

printf '%s\n' "$paths"
