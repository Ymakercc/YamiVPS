# YV2 opt-in: bounded memory and pressure counters, never process or journal data.
export LC_ALL=C
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 72
sys=$(uname -sr) || exit 72
last=0
disk=
while :; do
    up=$(cut -d. -f1 /proc/uptime)
    if [ -z "$disk" ] || [ $((up-last)) -ge 30 ]; then
        disk=$(df -Pk / | awk 'NR==2 {print $2,$3}')
        last=$up
    fi
    cpu=$(awk '/^cpu / {s=0;for(i=2;i<=9;i++)s+=$i;printf "%.0f %.0f",s,$5+$6}' /proc/stat)
    set -- $(awk 'BEGIN{t=a=s=f="-"}
      /^MemTotal:/{t=$2} /^MemAvailable:/{a=$2}
      /^SwapTotal:/{s=$2} /^SwapFree:/{f=$2}
      END{print t,a,s,f}' /proc/meminfo)
    net=$(awk '!/lo:/ && /:/ {sub(/^[^:]*:/,"");r+=$1;t+=$9}END{printf "%.0f %.0f",r,t}' /proc/net/dev)
    vm=$(awk 'BEGIN{i=o=k="-"} $1=="pswpin"{i=$2} $1=="pswpout"{o=$2} $1=="oom_kill"{k=$2} END{print i,o,k}' /proc/vmstat 2>/dev/null || true)
    psi=$(awk '/^some / && $2 ~ /^avg10=/{sub(/^avg10=/,"",$2);print $2;exit}' /proc/pressure/memory 2>/dev/null || true)
    [ -n "$vm" ] || vm="- - -"
    echo YV2 "$boot" $cpu "$1" "$2" $disk $net "$up" "$3" "$4" "$((up-last))" $vm "${psi:--}" "$sys"
    sleep 3
done
