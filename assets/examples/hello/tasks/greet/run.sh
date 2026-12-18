#!/bin/bash
# Greet someone: shows logging, stages, a skipped stage, progress and an artifact.
set -euo pipefail
# shellcheck source=/dev/null
. "${ADMINGUI_LIB:?run this task from admingui}"

stage_start prepare
case $LANGUAGE in
  english) greeting="Hello" ;;
  dutch) greeting="Hallo" ;;
  french) greeting="Bonjour" ;;
esac
if ((TIMES < 1 || TIMES > 20)); then
  die "TIMES must be between 1 and 20, not $TIMES" 2
fi
log_info "Greeting $WHO in $LANGUAGE" times="$TIMES" style="${GREETING_STYLE:-plain}"
log_debug "Signature from the environment file" signature="${HELLO_SIGNATURE:-none}"
stage_end prepare

stage_start greet
out="$ADMINGUI_ARTIFACT_DIR/greeting.txt"
for ((i = 1; i <= TIMES; i++)); do
  echo "$greeting, $WHO! ($i)" >>"$out"
  stage_progress greet "$((i * 100 / TIMES))%"
  sleep 0.3
done
if [[ $WHO == world ]]; then
  log_warn "Greeting the whole world; pick a name for a personal touch"
fi
stage_end greet SUCCESS "$TIMES greetings"

if [[ $SKIP_ARCHIVE == true ]]; then
  stage_skip archive "skipped on request"
else
  run_stage archive "Archive" tar -czf "$ADMINGUI_ARTIFACT_DIR/greeting.tar.gz" -C "$ADMINGUI_ARTIFACT_DIR" greeting.txt
fi

echo "This line was printed on stdout and is captured as console output."
set_message "Greeted $WHO $TIMES times"
set_progress 1
