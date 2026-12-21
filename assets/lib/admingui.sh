# admingui.sh: helpers for admingui task scripts (bash 4.4 or later).
#
#   . "$ADMINGUI_LIB"
#
#   log_info "Fetched invoices" count=1243          # also log_trace, log_debug, log_warn,
#   log_error "Customer has no address" id=1017     # log_error and log_fatal
#   stage_start fetch "Fetch data"
#   stage_progress fetch 0.4                        # or 40%
#   stage_end fetch                                 # SUCCESS (default), FAILED or SKIPPED
#   stage_skip upload "dry run"
#   run_stage build "Build report" ./build.sh       # start, run, end by exit status
#   set_message "Building report"; set_progress 45%
#   die "cannot continue" 3                         # log_fatal, fail the stage, exit 3
#
# The functions run aglog ($ADMINGUI_AGLOG, or aglog from PATH), which writes the log
# records to $ADMINGUI_LOG_FILE and keeps the status in $ADMINGUI_STATUS_FILE. Log
# records are tagged with the stage started last that is still RUNNING. The status
# lives only in that file, so calls from subshells and pipelines count too.
#
# Outside admingui (no $ADMINGUI_LOG_FILE), log lines are printed to stderr and the
# status functions do nothing, so scripts can be tried by hand. Without aglog the
# library does the same, with a warning. The library is safe under
# "set -euo pipefail" and defines only log_*, stage_*, run_stage, set_message,
# set_progress, die and names starting with __ag_.

if [[ -n ${__ag_loaded:-} ]]; then return 0; fi
__ag_loaded=1

__ag_cmd=${ADMINGUI_AGLOG:-}
if [[ -z $__ag_cmd ]]; then
  __ag_cmd=$(command -v aglog) || __ag_cmd=""
fi
if [[ -z $__ag_cmd && -n ${ADMINGUI_LOG_FILE:-} ]]; then
  printf 'admingui.sh: aglog not found: log lines go to stderr and the status is not kept\n' >&2
fi

# __ag ARG...: runs aglog. Without it, log lines go to stderr and the rest does nothing.
# No bare "return" here: in a trap handler it would return the status from before the
# trap (143 in a TERM trap), and under set -e end the handler early.
__ag() {
  if [[ -n $__ag_cmd ]]; then
    "$__ag_cmd" "$@"
  else
    __ag_fallback "$@"
  fi
}

__ag_fallback() {
  case $1 in
    trace | debug | info | warn | error | fatal)
      local sev=${1^^}
      shift 2 # the level and "--"
      printf '%(%H:%M:%S)T %-5s %s\n' -1 "$sev" "$*" >&2
      ;;
  esac
}

log_trace() { __ag trace -- "$@"; }
log_debug() { __ag debug -- "$@"; }
log_info()  { __ag info -- "$@"; }
log_warn()  { __ag warn -- "$@"; }
log_error() { __ag error -- "$@"; }
log_fatal() { __ag fatal -- "$@"; }

# stage_start ID [NAME]: the stage is RUNNING, and log records are tagged with it.
stage_start() { __ag stage start -- "$@"; }

# stage_end ID [SUCCESS|FAILED|SKIPPED] [MESSAGE]
stage_end() { __ag stage end -- "$@"; }

# stage_skip ID [MESSAGE]
stage_skip() { __ag stage skip -- "$@"; }

# stage_message ID MESSAGE
stage_message() { __ag stage message -- "$@"; }

# stage_progress ID FRACTION|PERCENT
stage_progress() { __ag stage progress -- "$@"; }

# set_message MESSAGE: the run's overall message.
set_message() { __ag message -- "$@"; }

# set_progress FRACTION|PERCENT: the run's overall progress.
set_progress() { __ag progress -- "$@"; }

# run_stage ID NAME COMMAND [ARG]...: runs a command as a stage, which ends SUCCESS or
# FAILED by its exit status. Returns that status. As with any command run in an "if",
# "set -e" does not apply inside COMMAND if it is a shell function.
run_stage() {
  local id=$1 name=$2 rc=0
  shift 2
  stage_start "$id" "$name" || return 1
  "$@" || rc=$?
  if ((rc == 0)); then
    stage_end "$id" SUCCESS
  else
    log_error "Stage $id failed" exit_code="$rc"
    stage_end "$id" FAILED "exit status $rc"
  fi
  return "$rc"
}

# die MESSAGE [EXIT_STATUS]: logs a fatal record, fails the current stage and exits.
die() {
  local stage=""
  log_fatal "$1" || true
  if [[ -n $__ag_cmd ]]; then
    stage=$("$__ag_cmd" stage current) || stage=""
  fi
  if [[ -n $stage ]]; then stage_end "$stage" FAILED "$1" || true; fi
  exit "${2:-1}"
}
