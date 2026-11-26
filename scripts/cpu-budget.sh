#!/bin/bash
# cpu-budget.sh — measure mcmon's own CPU cost with the correct /proc fields.
#
# utime is field 14 and stime field 15 of /proc/<pid>/stat. An earlier ad-hoc
# harness in this repo used `read -r _ … u _ s _`, which put utime in u and
# *cutime* in s, so it silently reported user time only (~2.2x too low).
#
# Usage: scripts/cpu-budget.sh [-k KEY] [-s SECONDS] [-b BINARY]
#   -k  key to send at startup, e.g. 3 for the Processes tab (default: none)
#   -s  measurement window in seconds (default 20)
#   -b  binary to run (default ./mcmon)
set -u

key=""
secs=20
bin="./mcmon"

while getopts "k:s:b:" opt; do
  case $opt in
    k) key=$OPTARG ;;
    s) secs=$OPTARG ;;
    b) bin=$OPTARG ;;
    *) echo "usage: $0 [-k key] [-s seconds] [-b binary]" >&2; exit 2 ;;
  esac
done

if [ ! -x "$bin" ]; then
  echo "$0: $bin not found (go build -o mcmon ./cmd/mcmon)" >&2
  exit 2
fi

log=$(mktemp -t mcmon-budget.XXXXXX)

if [ -n "$key" ]; then
  # Keep the pty open for the whole window, then quit cleanly.
  { printf '%s' "$key"; sleep $((secs + 12)); printf 'q'; } | \
    script -qec "$bin --interval=1s" "$log" >/dev/null 2>&1 &
else
  script -qec "$bin --interval=1s" "$log" >/dev/null 2>&1 &
fi
spid=$!

mpid=""
for _ in $(seq 1 50); do
  mpid=$(pgrep -P "$spid" | head -1)
  [ -n "$mpid" ] && break
  sleep 0.1
done
if [ -z "$mpid" ]; then
  echo "cpu-budget: mcmon did not start" >&2
  kill -TERM "$spid" 2>/dev/null
  exit 1
fi

# Settle: skip discovery, the first maps walk and the initial D-Bus listing.
sleep 6
read -r u1 s1 <<<"$(awk '{print $14, $15}' "/proc/$mpid/stat")"
sleep "$secs"
read -r u2 s2 <<<"$(awk '{print $14, $15}' "/proc/$mpid/stat")"

label=${key:-performance-tab}
awk -v l="$label" -v u1="$u1" -v u2="$u2" -v s1="$s1" -v s2="$s2" -v n="$secs" \
  'BEGIN{printf "%-18s %5.2f%% of one core (user %.2fs + sys %.2fs over %ds)\n", \
     l, ((u2+s2)-(u1+s1))/100/n*100, (u2-u1)/100, (s2-s1)/100, n}'

kill -TERM "$mpid" 2>/dev/null
wait "$spid" 2>/dev/null
rm -f "$log"