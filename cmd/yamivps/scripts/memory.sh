# One bounded, read-only snapshot. Never interpolate user or server data into a command.
export LC_ALL=C
boot=$(cat /proc/sys/kernel/random/boot_id) || exit 72
printf 'MH1 %s\n' "$boot"
sample() {
    if ! test -r /proc/vmstat; then
        awk '{print "T",$1,"- - -"}' /proc/uptime
        return
    fi
    awk 'BEGIN{tin=tout=oom=up="-"}
         FILENAME=="/proc/uptime"{up=$1}
         $1=="pswpin"{tin=$2}
         $1=="pswpout"{tout=$2}
         $1=="oom_kill"{oom=$2}
         END{print "T",up,tin,tout,oom}' /proc/uptime /proc/vmstat
}
sample
sleep 2 || exit 72
sample
page=$(getconf PAGESIZE 2>/dev/null) || page=-
awk -v page="$page" 'BEGIN{t=a=s=f="-"}
    $1=="MemTotal:"{t=$2}
    $1=="MemAvailable:"{a=$2}
    $1=="SwapTotal:"{s=$2}
    $1=="SwapFree:"{f=$2}
    END{print "M",t,a,s,f,page}' /proc/meminfo
if test -r /proc/pressure/memory; then
    awk '/^(some|full) /{sub("avg10=","",$2);sub("avg60=","",$3);sub("avg300=","",$4);print "P",$1,$2,$3,$4}' /proc/pressure/memory
fi
# Read at most 2048 status files. Never read process arguments, environments or memory.
printf '%s\n' /proc/[0-9]*/status | awk '
    NR>2048{cap=1;exit}
    {
        path=$0
        if(path !~ /^\/proc\/[0-9]+\/status$/){miss++;next}
        name="";swap=0
        while((rc=(getline line < path))>0){
            if(line ~ /^Name:/){sub(/^Name:[ \t]*/,"",line);gsub(/[^a-zA-Z0-9_+.:@-]/,"_",line);name=substr(line,1,32)}
            if(line ~ /^VmSwap:/){split(line,v);swap=v[2];break}
        }
        close(path)
        if(rc<0 || name==""){miss++;next}
        seen++
        if(swap+0>0) print "R",name,swap
    }
    END{print "S",seen+0,miss+0,cap+0}' 2>/dev/null
# Return timestamps only, never raw kernel messages. Empty input means unknown visibility.
if command -v journalctl >/dev/null 2>&1; then
    journalctl -q -k -b --no-pager -n 2000 -o short-unix 2>/dev/null |
    awk '$1 ~ /^[0-9]+[.][0-9]+$/{
            n++
            if($0 ~ /kernel: .*([Oo]ut of memory: |[Oo][Oo][Mm].*)Killed process [0-9]+ /){split($1,z,".");last[k%5]=z[1];k++}
         }
         END{print "J",n+0;for(i=k-1;i>=0 && i>=k-5;i--)print "K",last[i%5]}'
else
    echo 'J 0'
fi
printf 'END %s\n' "$(cat /proc/sys/kernel/random/boot_id)"
