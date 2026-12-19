# Helpers shared by the Docker scripts (deploy/scripts/) and the bare-metal scripts (deploy/bare/).
# Source it; do not run it. env_get and env_set work on the file named by ENV_FILE.
# shellcheck shell=bash

if [[ -t 1 ]]; then
  C_RED=$'\033[31m'; C_YEL=$'\033[33m'; C_GRN=$'\033[32m'; C_OFF=$'\033[0m'
else
  C_RED=""; C_YEL=""; C_GRN=""; C_OFF=""
fi

info() { printf '%s\n' "$*"; }
ok()   { printf '%s[ok]%s %s\n' "$C_GRN" "$C_OFF" "$*"; }
warn() { printf '%s[warn]%s %s\n' "$C_YEL" "$C_OFF" "$*" >&2; }
die()  { printf '%s[error]%s %s\n' "$C_RED" "$C_OFF" "$*" >&2; exit 1; }

have() { command -v "$1" >/dev/null 2>&1; }

# env_get KEY: print the value of KEY from .env (no shell evaluation; empty if absent).
env_get() {
  [[ -f "$ENV_FILE" ]] || return 0
  awk -v k="$1" 'index($0, k "=") == 1 { print substr($0, length(k) + 2); exit }' "$ENV_FILE"
}

# env_set KEY VALUE: set KEY in .env, replacing an existing line or appending. Values are passed
# through the environment, so no quoting or escaping problems.
env_set() {
  local key="$1" val="$2" tmp
  [[ -f "$ENV_FILE" ]] || { : >"$ENV_FILE"; chmod 600 "$ENV_FILE"; }
  tmp="$(mktemp "$ENV_FILE.XXXXXX")"
  K="$key" V="$val" awk '
    BEGIN { k = ENVIRON["K"]; v = ENVIRON["V"]; done = 0 }
    index($0, k "=") == 1 { if (!done) { print k "=" v; done = 1 } ; next }
    { print }
    END { if (!done) print k "=" v }
  ' "$ENV_FILE" >"$tmp"
  chmod 600 "$tmp"
  mv "$tmp" "$ENV_FILE"
}

# confirm "question": ask y/N; returns 0 only for an explicit yes. ASSUME_YES=1 skips the prompt.
confirm() {
  if [[ "${ASSUME_YES:-0}" == "1" ]]; then return 0; fi
  local reply
  read -r -p "$1 [y/N] " reply || return 1
  [[ "$reply" == "y" || "$reply" == "Y" || "$reply" == "yes" ]]
}

# confirm_typed EXPECTED "prompt": the user must type EXPECTED exactly. ASSUME_YES does not bypass it.
confirm_typed() {
  local expected="$1" reply
  read -r -p "$2 " reply || return 1
  [[ "$reply" == "$expected" ]]
}

# latest_backup DIR: name of the newest timestamped backup directory in DIR (empty if none).
latest_backup() {
  local d last=""
  for d in "$1"/20*Z; do [[ -d "$d" ]] && last="${d##*/}"; done
  echo "$last"
}

# Mask emails, bearer tokens, IPv4 addresses and common secret assignments in text from stdin.
redact() {
  sed -E \
    -e 's/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/<email>/g' \
    -e 's/(Bearer )[A-Za-z0-9._~+\/=-]+/\1<token>/g' \
    -e 's/[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}/<ip>/g' \
    -e 's/((PASSWORD|SECRET|KEY|TOKEN)[A-Z_]*=)[^[:space:]]+/\1<redacted>/g' \
    -e 's#(postgres(ql)?://[^:/@]+:)[^@]+@#\1<redacted>@#g'
}
