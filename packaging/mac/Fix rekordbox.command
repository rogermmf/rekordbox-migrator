#!/bin/zsh
# Double-click to repair rekordbox settings that still point at another computer.
# Thin wrapper: all the logic lives in `RekordboxMigrator fixpaths`.
here="${0:A:h}"
app="$here/RekordboxMigrator.app"
bin="$app/Contents/MacOS/RekordboxMigrator"
if [[ ! -x "$bin" ]]; then
  echo "Could not find RekordboxMigrator.app next to this file."
  echo "Put 'Fix rekordbox.command' in the same folder as RekordboxMigrator.app."
  read -r "?Press Return to close. "
  exit 1
fi
xattr -dr com.apple.quarantine "$app" 2>/dev/null
"$bin" fixpaths
rc=$?
echo
echo "Finished with code $rc  (0 = done, 2 = nothing was changed, 1 = something needs attention)."
read -r "?Press Return to close. "
exit $rc
