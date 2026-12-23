export_tracked_files() {
  local repo="$1" dest="$2" rel src target listing
  rm -rf "$dest"
  mkdir -p "$dest"
  # The listing goes to a file first: a failing git inside a process
  # substitution does not stop the script, so an empty export would scan nothing.
  listing="$dest.ls"
  if ! git -C "$repo" ls-files -z > "$listing"; then
    rm -f "$listing"
    return 1
  fi
  if [ ! -s "$listing" ]; then
    rm -f "$listing"
    return 1
  fi
  while IFS= read -r -d '' rel; do
    src="$repo/$rel"
    if [ ! -e "$src" ] && [ ! -L "$src" ]; then
      continue
    fi
    target="$dest/$rel"
    mkdir -p "$(dirname "$target")"
    cp -P -- "$src" "$target"
  done < "$listing"
  rm -f "$listing"
}
