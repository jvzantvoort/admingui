#!/bin/bash
# {{.Name}} ({{.Project}}/{{.ID}})
#
# admingui runs this with the project's environment file sourced, the parameters as
# environment variables and $ADMINGUI_LIB pointing at the helper library. Exit 0 for
# success; any other status marks the run FAILED. See TASK_CONTRACT.md.
set -euo pipefail
# shellcheck source=/dev/null
. "${ADMINGUI_LIB:?run this task from admingui, or set ADMINGUI_LIB (admingui lib > lib.sh)}"

stage_start prepare
log_info "Preparing" target="$TARGET"
stage_end prepare

stage_start work
log_info "Working on $TARGET"
# Files written to $ADMINGUI_ARTIFACT_DIR show up in the Artifacts tab.
echo "done: $TARGET" >"${ADMINGUI_ARTIFACT_DIR:-.}/result.txt"
stage_end work

set_message "Finished $TARGET"
