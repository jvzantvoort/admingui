# admingui task launcher (docs/DESIGN.md section 7.2). Run as: bash -c "<this>" admingui-launcher
#
# The supervisor passes everything in the environment:
#   ADMINGUI_ENV_FILE        project environment file to source (may be empty)
#   ADMINGUI_REASSERT        names to set again after sourcing; values in __AG_<NAME>
#   ADMINGUI_WARN_CHANGED    names to warn about when the environment file changed them
#   ADMINGUI_SHELL, ADMINGUI_COMMAND, ADMINGUI_WORKDIR

# 1. Source the project environment file. set -a exports plain NAME=value assignments too.
if [ -n "$ADMINGUI_ENV_FILE" ]; then
  if [ ! -r "$ADMINGUI_ENV_FILE" ]; then
    echo "admingui: cannot read environment file $ADMINGUI_ENV_FILE" >&2
    exit 125
  fi
  set -a
  . "$ADMINGUI_ENV_FILE"
  __ag_rc=$?
  set +a
  if [ "$__ag_rc" -ne 0 ]; then
    echo "admingui: warning: environment file returned status $__ag_rc" >&2
  fi
  unset __ag_rc
fi

# 2. Re-assert the values that must win over the environment file.
for __ag_n in $ADMINGUI_WARN_CHANGED; do
  __ag_v="__AG_$__ag_n"
  if [ "${!__ag_n-}" != "${!__ag_v-}" ]; then
    echo "admingui: warning: the environment file changed $__ag_n to '${!__ag_n-}'; using '${!__ag_v-}'" >&2
  fi
done
for __ag_n in $ADMINGUI_REASSERT; do
  __ag_v="__AG_$__ag_n"
  export "$__ag_n=${!__ag_v}"
  unset "$__ag_v"
done
unset __ag_n __ag_v ADMINGUI_REASSERT ADMINGUI_WARN_CHANGED

# 3. Run the task command.
cd "$ADMINGUI_WORKDIR" || exit 125
if [ "$ADMINGUI_SHELL" = /bin/bash ]; then
  eval "$ADMINGUI_COMMAND" # functions from the environment file are usable
else
  exec "$ADMINGUI_SHELL" -c "$ADMINGUI_COMMAND"
fi
