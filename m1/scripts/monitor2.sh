# YV2 opt-in: only basic counters and swap capacity, never process or journal data.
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
    echo YV2 "$boot" $cpu "$1" "$2" $disk $net "$up" "$3" "$4" "$((up-last))" "$sys"
    sleep 3
done
