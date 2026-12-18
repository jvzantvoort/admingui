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
# Log records go to $ADMINGUI_LOG_FILE as one JSON object per line, tagged with the stage
# started last. Stage states, the message and the progress are kept in shell variables
# and written to $ADMINGUI_STATUS_FILE (atomically) on every change; stages declared in
# task.yaml ($ADMINGUI_STAGES) start as PENDING. Changes made in a subshell, such as a
# pipeline or ( … ), do not reach the parent shell's status.
#
# Outside admingui (no $ADMINGUI_LOG_FILE), log lines are printed to stderr and the
# status functions do nothing, so scripts can be tried by hand. The library is safe
# under "set -euo pipefail" and defines only log_*, stage_*, run_stage, set_message,
# set_progress, die and names starting with __ag_.

if [[ -n ${__ag_loaded:-} ]]; then return 0; fi
__ag_loaded=1

__ag_stage=""                               # stage for log records
__ag_message=""
__ag_progress=""
__ag_ids=()                                 # stage IDs in order
declare -A __ag_name=() __ag_state=() __ag_start=() __ag_end=() __ag_msg=() __ag_prog=()

for __ag_id in ${ADMINGUI_STAGES:-}; do
  __ag_ids+=("$__ag_id")
  __ag_state[$__ag_id]=PENDING
done
unset __ag_id

# __ag_now sets __ag_ts to the current UTC time, RFC 3339 with microseconds.
__ag_now() {
  local t=${EPOCHREALTIME/,/.}
  TZ=UTC printf -v __ag_ts '%(%Y-%m-%dT%H:%M:%S)T.%sZ' "${t%.*}" "${t#*.}"
}

# __ag_json sets __ag_j to $1 as a JSON string, quotes included.
__ag_json() {
  local s=$1 c i out
  s=${s//\\/\\\\}
  s=${s//\"/\\\"}
  s=${s//$'\n'/\\n}
  s=${s//$'\r'/\\r}
  s=${s//$'\t'/\\t}
  if [[ $s == *[[:cntrl:]]* ]]; then
    out=""
    for ((i = 0; i < ${#s}; i++)); do
      c=${s:i:1}
      if [[ $c == [[:cntrl:]] ]]; then
        printf -v c '\\u%04x' "'$c"
      fi
      out+=$c
    done
    s=$out
  fi
  __ag_j="\"$s\""
}

# __ag_value sets __ag_j to $1 as JSON: numbers and true/false as such, else a string.
__ag_value() {
  if [[ $1 =~ ^-?(0|[1-9][0-9]*)(\.[0-9]+)?$ || $1 == true || $1 == false ]]; then
    __ag_j=$1
  else
    __ag_json "$1"
  fi
}

# __ag_fraction sets __ag_f to a progress value: 0.45, 1 or 45%. It fails otherwise.
__ag_fraction() {
  local p=$1
  if [[ $p =~ ^([0-9]{1,3})%$ ]] && ((BASH_REMATCH[1] <= 100)); then
    p=${BASH_REMATCH[1]}
    if ((p == 100)); then __ag_f=1; else printf -v __ag_f '0.%02d' "$p"; fi
    return 0
  fi
  if [[ $p =~ ^(0(\.[0-9]+)?|1(\.0+)?|\.[0-9]+)$ ]]; then
    __ag_f=$p
    [[ $__ag_f == .* ]] && __ag_f=0$__ag_f
    return 0
  fi
  printf 'admingui.sh: progress must be between 0 and 1, or a percentage: %q\n' "$1" >&2
  return 1
}

__ag_log() {
  local sev=$1 msg=$2 kv key line attrs=""
  shift 2
  if [[ -z ${ADMINGUI_LOG_FILE:-} ]]; then
    __ag_now
    line="${__ag_ts:11:12} $(printf '%-5s' "$sev")"
    [[ -n $__ag_stage ]] && line+=" [$__ag_stage]"
    line+=" $msg"
    (($#)) && line+=" $*"
    printf '%s\n' "$line" >&2
    return 0
  fi
  __ag_now
  __ag_json "$msg"
  line="{\"time\":\"$__ag_ts\",\"severity_text\":\"$sev\",\"body\":$__ag_j"
  if [[ -n $__ag_stage ]]; then
    __ag_json "$__ag_stage"
    line+=",\"stage\":$__ag_j"
  fi
  for kv in "$@"; do
    key=${kv%%=*}
    [[ $kv == *=* ]] || kv="$kv="
    __ag_json "$key"
    attrs+=",$__ag_j:"
    __ag_value "${kv#*=}"
    attrs+=$__ag_j
  done
  [[ -n $attrs ]] && line+=",\"attributes\":{${attrs#,}}"
  printf '%s}\n' "$line" >>"$ADMINGUI_LOG_FILE"
}

log_trace() { __ag_log TRACE "$@"; }
log_debug() { __ag_log DEBUG "$@"; }
log_info()  { __ag_log INFO "$@"; }
log_warn()  { __ag_log WARN "$@"; }
log_error() { __ag_log ERROR "$@"; }
log_fatal() { __ag_log FATAL "$@"; }

# __ag_write writes status.json: to a temporary file, then renamed into place.
__ag_write() {
  [[ -n ${ADMINGUI_STATUS_FILE:-} ]] || return 0
  local out id sep="" tmp
  __ag_now
  out="{\"schema_version\":1,\"updated_at\":\"$__ag_ts\""
  if [[ -n $__ag_message ]]; then __ag_json "$__ag_message"; out+=",\"message\":$__ag_j"; fi
  [[ -n $__ag_progress ]] && out+=",\"progress\":$__ag_progress"
  out+=",\"stages\":["
  for id in "${__ag_ids[@]}"; do
    __ag_json "$id"
    out+="$sep{\"id\":$__ag_j,\"state\":\"${__ag_state[$id]}\""
    sep=","
    if [[ -n ${__ag_name[$id]:-} ]]; then __ag_json "${__ag_name[$id]}"; out+=",\"name\":$__ag_j"; fi
    [[ -n ${__ag_start[$id]:-} ]] && out+=",\"started_at\":\"${__ag_start[$id]}\""
    [[ -n ${__ag_end[$id]:-} ]] && out+=",\"ended_at\":\"${__ag_end[$id]}\""
    if [[ -n ${__ag_msg[$id]:-} ]]; then __ag_json "${__ag_msg[$id]}"; out+=",\"message\":$__ag_j"; fi
    [[ -n ${__ag_prog[$id]:-} ]] && out+=",\"progress\":${__ag_prog[$id]}"
    out+="}"
  done
  out+="]}"
  tmp="$ADMINGUI_STATUS_FILE.$BASHPID.tmp"
  printf '%s\n' "$out" >"$tmp" && mv -f -- "$tmp" "$ADMINGUI_STATUS_FILE"
}

# __ag_check_id fails for a stage ID the status format does not allow.
__ag_check_id() {
  if [[ ! $1 =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]]; then
    printf 'admingui.sh: invalid stage ID %q (letters, digits, ".", "_" and "-")\n' "$1" >&2
    return 1
  fi
  if [[ -z ${__ag_state[$1]:-} ]]; then
    __ag_ids+=("$1")
    __ag_state[$1]=PENDING
  fi
}

# stage_start ID [NAME]: the stage is RUNNING, and log records are tagged with it.
stage_start() {
  __ag_check_id "$1" || return 1
  [[ $# -ge 2 ]] && __ag_name[$1]=$2
  __ag_now
  __ag_state[$1]=RUNNING
  __ag_start[$1]=$__ag_ts
  __ag_end[$1]=""
  __ag_prog[$1]=""
  __ag_stage=$1
  __ag_write
}

# stage_end ID [SUCCESS|FAILED|SKIPPED] [MESSAGE]
stage_end() {
  local state=${2:-SUCCESS}
  __ag_check_id "$1" || return 1
  case $state in
    SUCCESS | FAILED | SKIPPED) ;;
    *) printf 'admingui.sh: stage_end: state must be SUCCESS, FAILED or SKIPPED, not %q\n' "$state" >&2; return 1 ;;
  esac
  __ag_now
  __ag_state[$1]=$state
  __ag_end[$1]=$__ag_ts
  [[ $# -ge 3 ]] && __ag_msg[$1]=$3
  [[ $state == SUCCESS ]] && __ag_prog[$1]=""
  [[ $__ag_stage == "$1" ]] && __ag_stage=""
  __ag_write
}

# stage_skip ID [MESSAGE]
stage_skip() { stage_end "$1" SKIPPED "${@:2}"; }

# stage_message ID MESSAGE
stage_message() {
  __ag_check_id "$1" || return 1
  __ag_msg[$1]=$2
  __ag_write
}

# stage_progress ID FRACTION|PERCENT
stage_progress() {
  __ag_check_id "$1" || return 1
  __ag_fraction "$2" || return 1
  __ag_prog[$1]=$__ag_f
  __ag_write
}

# set_message MESSAGE: the run's overall message.
set_message() {
  __ag_message=$1
  __ag_write
}

# set_progress FRACTION|PERCENT: the run's overall progress.
set_progress() {
  __ag_fraction "$1" || return 1
  __ag_progress=$__ag_f
  __ag_write
}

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
  log_fatal "$1"
  [[ -n $__ag_stage ]] && stage_end "$__ag_stage" FAILED "$1"
  exit "${2:-1}"
}
