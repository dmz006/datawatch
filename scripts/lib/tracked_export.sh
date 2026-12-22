export_tracked_files() {
  local repo="$1" dest="$2" rel src target
  rm -rf "$dest"
  mkdir -p "$dest"
  while IFS= read -r -d '' rel; do
    src="$repo/$rel"
    if [ ! -e "$src" ] && [ ! -L "$src" ]; then
      continue
    fi
    target="$dest/$rel"
    mkdir -p "$(dirname "$target")"
    cp -P -- "$src" "$target"
  done < <(git -C "$repo" ls-files -z)
}
