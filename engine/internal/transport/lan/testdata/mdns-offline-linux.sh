#!/bin/sh
# Run only in a new Docker network namespace. Never reconfigure host links.
set -eu
binary=$(mktemp)
trap 'rm -f "$binary"' EXIT
GOOS=linux CGO_ENABLED=0 GOARCH="$(docker version --format '{{.Server.Arch}}')" go test -c -o "$binary" ./engine/internal/transport/lan
docker run --rm --network none --cap-add NET_ADMIN --sysctl net.ipv6.conf.default.disable_ipv6=1 \
  -v "$binary:/lan.test:ro" -e UNIC_LAN_E2E=1 -e UNIC_MDNS_E2E=1 \
  -e UNIC_MDNS_CHANGE_IP=1 alpine:latest sh -ec '
  test -z "$(ip -o addr show up scope global)"
  ip link set lo multicast on
  for id in 1 2; do
    ip link add eth$id type dummy
    ip link set eth$id up
    ip addr add 192.168.$id.3/24 dev eth$id
  done
  test -z "$(ip route | grep "^default")"
  /lan.test -test.run "^TestLANApprovedSessionEndToEnd$" -test.v
  for dev in eth1 eth2; do
    test "$(cat /sys/class/net/$dev/statistics/tx_packets)" = 0
  done
  echo "wan_routes=0 nonloopback_packets=0"
'
