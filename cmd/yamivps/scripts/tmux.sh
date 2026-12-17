set -eu
boot=$(cat /proc/sys/kernel/random/boot_id)
uid=$(id -u)
identity() {
    info=$(tmux -N display-message -p -t '=yamivps:' '#{pid}:#{session_id}:#{session_created}:#{pane_id}') || return 1
    pid=${info%%:*}
    case "$pid" in ''|*[!0-9]*) return 1 ;; esac
    start=$(awk '{print $22}' "/proc/$pid/stat") || return 1
    printf '%s:%s:%s:%s' "$boot" "$uid" "$start" "$info"
}
before=$(identity) || exit 78
pane=${before##*:}
content=$(tmux -N capture-pane -p -t "$pane") || exit 78
after=$(identity) || exit 78
[ "$before" = "$after" ] || exit 78
printf '%s\n%s\n' "$before" "$content"
