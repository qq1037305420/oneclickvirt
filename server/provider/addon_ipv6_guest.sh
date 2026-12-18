#!/bin/sh
# OneClickVirt independent IPv6; only touch the dedicated routed NIC.
set -eu
export LC_ALL=C
nic='@NIC@'
address='@ADDRESS@'
gateway='@GATEWAY@'
table=26602
priority=10602

# Refuse to replace unrelated policy routing. Missing table is normal on reboot.
routes=$(ip -N -6 route show table "$table" 2>&1) || case "$routes" in
  *"FIB table does not exist"*) routes= ;;
  *) echo "$routes" >&2; exit 1 ;;
esac
if [ -n "$routes" ]; then
  printf '%s\n' "$routes" | awk -v gateway="$gateway" -v nic="$nic" '
    $1 == "default" && $2 == "via" && $3 == gateway && $4 == "dev" && $5 == nic { ok++ }
    END { exit !(NR == 1 && ok == 1) }' || { echo "IPv6 route table already used" >&2; exit 1; }
fi
rules=$(ip -N -6 rule show)
rule=$(printf '%s\n' "$rules" | awk -v address="$address" -v table="$table" -v priority="$priority:" '
  $2=="from" && ($3==address || $3==address "/128") && $4=="lookup" && $5==table && NF==5 { own=1; next }
  $1==priority || ($4=="lookup" && $5==table) { conflict=1 }
  END { if (conflict) exit 1; print own+0 }') || { echo "IPv6 routing rule already used" >&2; exit 1; }

ip link set dev "$nic" up
ip -6 addr replace "$address/128" dev "$nic"
if [ -z "$routes" ]; then
  ip -6 route add default via "$gateway" dev "$nic" onlink table "$table"
fi
if [ "$rule" = 0 ]; then
  ip -6 rule add pref "$priority" from "$address/128" lookup "$table"
fi

# Old OneClickVirt devices used ipv6.gateway=auto. Remove only the default
# installed on our own routed device, never a route on the original NIC.
old=$(ip -6 route show table main default dev "$nic")
if printf '%s\n' "$old" | awk -v gateway="$gateway" '$1=="default" && $2=="via" && $3==gateway { found=1 } END { exit !found }'; then
  ip -6 route del default via "$gateway" dev "$nic" table main
fi
