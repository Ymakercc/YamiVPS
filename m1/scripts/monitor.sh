export LC_ALL=C;
test -r /proc/stat || exit 72;
boot=$(cat /proc/sys/kernel/random/boot_id)
sys=$(uname -sr)
while :; do
set -- $(awk '/^cpu / {s=0;for(i=2;i<=9;i++)s+=$i;printf "%.0f %.0f",s,$5+$6}' /proc/stat)
mem=$(awk '/^MemTotal:/{t=$2}/^MemAvailable:/{print t,$2}' /proc/meminfo)
disk=$(df -Pk / | awk 'NR==2 {print $2,$3}')
net=$(awk '!/lo:/ && /:/ {sub(/^[^:]*:/,"");r+=$1;t+=$9}END{printf "%.0f %.0f",r,t}' /proc/net/dev)
up=$(cut -d. -f1 /proc/uptime)
echo YV1 $boot $1 $2 $mem $disk $net $up "$sys"
sleep 3
done
