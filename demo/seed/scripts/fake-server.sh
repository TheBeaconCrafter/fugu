#!/usr/bin/env bash
# Fugu demo game server.
#
# A tiny, download-free stand-in for a real game server so the console,
# start/stop and stats views of the panel have something to show. It prints
# fake log lines, simulates players joining and leaving, and answers a few
# console commands on stdin. It only uses bash builtins in its main loop so
# it costs next to nothing while idle.
#
# The ${...} tokens for motd, maxplayers and world are replaced by the panel
# (writefile operation) with the server's variables before this file is
# written to disk.

# shellcheck disable=SC2154 # motd, maxplayers and world are template tokens, see above
MOTD="${motd}"
MAX_PLAYERS="${maxplayers}"
WORLD="${world}"
TICK_SECONDS="${FUGU_DEMO_TICK:-6}"
# when set, the server "crashes" after this many idle ticks (used by the crashy demo server)
CRASH_AFTER="${FUGU_DEMO_CRASH_AFTER:-}"

case "$MAX_PLAYERS" in
  ''|*[!0-9]*) MAX_PLAYERS=10 ;;
esac

POOL=(Takifugu Blowfish Porcupine Boxfish Sunfish Tetraodon Pufferella Spike Inflato Bubbles)
ONLINE=()
CHAT=("anyone seen the reef boss?" "brb, inflating" "lag?" "gg" "who built the kelp tower" "I found diamonds. Or pebbles." "trade 3 urchins for 1 sponge")

log() {
  printf '[%(%H:%M:%S)T] [Server thread/%s]: %s\n' -1 "$1" "$2"
}

is_online() {
  local p
  for p in "${ONLINE[@]}"; do
    [ "$p" = "$1" ] && return 0
  done
  return 1
}

join_random() {
  [ "${#ONLINE[@]}" -ge "$MAX_PLAYERS" ] && return
  local candidate="${POOL[RANDOM % ${#POOL[@]}]}"
  is_online "$candidate" && return
  ONLINE+=("$candidate")
  log INFO "$candidate joined the game"
}

leave() {
  local who="$1" kept=() p
  for p in "${ONLINE[@]}"; do
    [ "$p" != "$who" ] && kept+=("$p")
  done
  ONLINE=("${kept[@]}")
}

leave_random() {
  [ "${#ONLINE[@]}" -eq 0 ] && return
  local who="${ONLINE[RANDOM % ${#ONLINE[@]}]}"
  leave "$who"
  log INFO "$who left the game"
}

random_event() {
  case $((RANDOM % 6)) in
    0|1) join_random ;;
    2) leave_random ;;
    3)
      if [ "${#ONLINE[@]}" -gt 0 ]; then
        log INFO "<${ONLINE[RANDOM % ${#ONLINE[@]}]}> ${CHAT[RANDOM % ${#CHAT[@]}]}"
      fi
      ;;
    4) log INFO "Saving chunks for level '$WORLD'" ;;
    *) ;;
  esac
}

list_players() {
  # IFS only joins with its first character, so build ", " separators by hand
  local names="" p
  for p in "${ONLINE[@]}"; do
    names="${names:+$names, }$p"
  done
  log INFO "There are ${#ONLINE[@]} of a max of $MAX_PLAYERS players online: $names"
}

handle() {
  local cmd="$1" arg="$2"
  case "$cmd" in
    '') ;;
    help|'?')
      log INFO "Available commands: help, list, say <msg>, tps, save, kick <player>, op <player>, crash, stop"
      ;;
    list) list_players ;;
    say) log INFO "[Server] $arg" ;;
    tps) log INFO "TPS from last 1m, 5m, 15m: 20.0, 20.0, 19.9" ;;
    save|save-all)
      log INFO "Saving the game (this may take a moment!)"
      log INFO "Saved the game"
      ;;
    kick)
      if is_online "$arg"; then
        leave "$arg"
        log INFO "Kicked $arg from the game"
      else
        log WARN "No player was found: $arg"
      fi
      ;;
    op) log INFO "Made $arg a server operator" ;;
    crash)
      log ERROR "Encountered an unexpected exception"
      log ERROR "java.lang.OutOfMemoryError: the pufferfish inflated beyond the heap"
      exit 1
      ;;
    stop)
      log INFO "Stopping the server"
      log INFO "Saving players"
      log INFO "Saving worlds"
      log INFO "Closing Server"
      exit 0
      ;;
    *) log INFO "Unknown command. Type \"help\" for help." ;;
  esac
}

trap 'log INFO "Received shutdown signal"; exit 0' TERM INT

log INFO "Starting Fugu demo server version 1.0.0"
log INFO "Loading properties"
log INFO "Default game type: SURVIVAL"
log INFO "MOTD: $MOTD"
log INFO "Preparing level \"$WORLD\""
for pct in 12 47 83 100; do
  log INFO "Preparing spawn area: $pct%"
done
log INFO "Done! For help, type \"help\""

ticks=0
while true; do
  if IFS= read -r -t "$TICK_SECONDS" line; then
    line="${line%$'\r'}"
    cmd="${line%% *}"
    arg=""
    [ "$cmd" != "$line" ] && arg="${line#* }"
    handle "$cmd" "$arg"
  else
    status=$?
    if [ "$status" -le 128 ]; then
      # stdin closed (EOF): keep running, but do not spin.
      sleep "$TICK_SECONDS"
    fi
    ticks=$((ticks + 1))
    if [ -n "$CRASH_AFTER" ] && [ "$ticks" -ge "$CRASH_AFTER" ]; then
      handle crash ""
    fi
    random_event
  fi
done
