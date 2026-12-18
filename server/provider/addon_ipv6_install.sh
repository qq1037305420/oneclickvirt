#!/bin/sh
# Arguments are complete, controller-generated scripts.
set -eu
umask 022
command -v ip >/dev/null

# Never replace an unrelated file. An exact existing copy is safe to reuse.
put() {
  path=$1
  mode=$2
  data=$3
  [ ! -L "$path" ]
  if [ -e "$path" ]; then
    [ -f "$path" ]
    printf '%s\n' "$data" | cmp -s - "$path"
    return
  fi
  tmp=$(mktemp "${path}.XXXXXX")
  (trap 'rm -f "$tmp"' EXIT
   printf '%s\n' "$data" > "$tmp"
   chmod "$mode" "$tmp"
   ln "$tmp" "$path")
}

if [ -d /run/systemd/system ] && command -v systemctl >/dev/null; then
  init=systemd
elif [ -x /sbin/openrc-run ] && command -v rc-update >/dev/null; then
  init=openrc
else
  echo 'unsupported guest init' >&2
  exit 78
fi
mkdir -p /usr/local/sbin
put /usr/local/sbin/oneclickvirt-independent-ipv6 0755 "$1"
case "$init" in
  systemd)
    put /etc/systemd/system/oneclickvirt-independent-ipv6.service 0644 "$2"
    systemctl enable oneclickvirt-independent-ipv6.service
    ;;
  openrc)
    put /etc/init.d/oneclickvirt-independent-ipv6 0755 "$3"
    rc-update add oneclickvirt-independent-ipv6 default
    ;;
esac
/usr/local/sbin/oneclickvirt-independent-ipv6
