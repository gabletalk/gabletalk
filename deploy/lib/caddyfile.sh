# Render a Caddyfile from deploy/Caddyfile.tmpl. Shared by the Docker scripts (deploy/scripts/) and
# the bare-metal scripts (deploy/bare/). Source it; do not run it.
# shellcheck shell=bash

# caddyfile_render TEMPLATE OUTPUT: inputs come from these variables (unset = empty):
#   CF_MODE          auto | files | internal | proxy
#   CF_DOMAIN        site domain
#   CF_ACME_EMAIL    auto only
#   CF_TRUSTED       proxy only: gateway addresses (IP addresses or CIDR ranges, space-separated)
#   CF_UPLOAD_MB     per-file upload limit in MB
#   CF_UPSTREAM      address of the app, e.g. app:8080 or 127.0.0.1:8080
#   CF_CERT_DIR      files only: directory holding cert.pem and key.pem, as Caddy sees it
#   CF_PROXY_SITE    proxy only: site address, e.g. :80
#   CF_PROXY_BIND    proxy only, optional: interface Caddy listens on, e.g. 127.0.0.1
# Prints a message and returns 1 on invalid input; OUTPUT is then left unchanged.
caddyfile_render() {
  local tmpl="$1" out="$2" mode="${CF_MODE:-auto}" global site tls client tmp
  site="${CF_DOMAIN:-}"
  [[ "${CF_UPLOAD_MB:-}" =~ ^[0-9]+$ ]] || { echo "UPLOAD_MAX_MB must be a number (got \"${CF_UPLOAD_MB:-}\")" >&2; return 1; }
  [[ "${CF_UPSTREAM:-}" =~ ^[A-Za-z0-9.:_-]+$ ]] || { echo "invalid app address \"${CF_UPSTREAM:-}\"" >&2; return 1; }
  client="# The app reads the client address from X-Forwarded-For, which Caddy sets."
  case "$mode" in
    auto)
      global="email ${CF_ACME_EMAIL:-}"
      tls="# TLS_MODE=auto: public certificate, obtained and renewed automatically" ;;
    files)
      global="# TLS_MODE=files: your own certificate (Caddy does not renew it)"
      tls="tls ${CF_CERT_DIR}/cert.pem ${CF_CERT_DIR}/key.pem" ;;
    internal)
      global=$'# TLS_MODE=internal: Caddy\'s own certificate authority\nskip_install_trust'
      tls="tls internal" ;;
    proxy)
      [[ "${CF_TRUSTED:-}" =~ ^[0-9A-Fa-f:./_a-z\ ]+$ ]] || { echo "TRUSTED_PROXIES must list the addresses of your gateway (IP addresses or CIDR ranges)." >&2; return 1; }
      # Strict: read X-Forwarded-For from the right, so a client cannot pass its own value off as its address.
      global=$'# TLS_MODE=proxy: your gateway terminates HTTPS\nauto_https off\nservers {\n\ttrusted_proxies static '"$CF_TRUSTED"$'\n\ttrusted_proxies_strict\n}'
      site="${CF_PROXY_SITE:-:80}"
      tls="# Plain HTTP: only your gateway (TRUSTED_PROXIES) should reach this port."
      [[ -n "${CF_PROXY_BIND:-}" ]] && tls+=$'\n'"bind $CF_PROXY_BIND"
      client=$'# The client address as your gateway reported it; others cannot set it.\nheader_up X-Forwarded-For {client_ip}' ;;
    *) echo "TLS_MODE must be auto, files, internal or proxy (got \"$mode\")." >&2; return 1 ;;
  esac
  tmp="$(mktemp "$out.XXXXXX")" || return 1
  G="$global" S="$site" T="$tls" C="$client" U="$CF_UPLOAD_MB" P="$CF_UPSTREAM" awk '
    function put(v,   n, i, a, ind) {
      ind = $0; sub(/[^ \t].*/, "", ind)
      n = split(v, a, "\n"); for (i = 1; i <= n; i++) print ind a[i]
    }
    /^[ \t]*__GLOBAL_OPTIONS__$/ { put(ENVIRON["G"]); next }
    /^[ \t]*__SITE_ADDRESS__ \{$/ { print ENVIRON["S"] " {"; next }
    /^[ \t]*__TLS__$/ { put(ENVIRON["T"]); next }
    /^[ \t]*__CLIENT_IP__$/ { put(ENVIRON["C"]); next }
    { gsub(/__UPLOAD_MAX_MB__/, ENVIRON["U"]); gsub(/__UPSTREAM__/, ENVIRON["P"]); print }
  ' "$tmpl" >"$tmp" || { rm -f "$tmp"; return 1; }
  chmod 644 "$tmp"
  mv "$tmp" "$out"
}
