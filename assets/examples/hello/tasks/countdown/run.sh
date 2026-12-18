#!/bin/bash
# Countdown: a long-running task without declared stages. Shows progress, cancellation
# (Stop sends SIGTERM) and failure.
set -euo pipefail
# shellcheck source=/dev/null
. "${ADMINGUI_LIB:?run this task from admingui}"

total=$SECONDS_LEFT
n=$total
trap 'log_warn "Stopped with $n seconds to go"; stage_end count FAILED "stopped"; exit 143' TERM

stage_start count "Count down from $total"
for ((n = total; n > 0; n--)); do
  if ((n == FAIL_AT)); then
    die "Failing at $n, as asked" 3
  fi
  ((n % 10 == 0 || n <= 5)) && log_info "$n seconds to go"
  stage_progress count "$(((total - n) * 100 / total))%"
  set_message "$n seconds to go"
  sleep 1 &
  wait $!   # wait, unlike sleep, lets the TERM trap run at once
done
stage_end count SUCCESS "Lift-off"
set_message "Lift-off"
