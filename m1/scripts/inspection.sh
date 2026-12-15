(
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C SYSTEMD_COLORS=0
# Only the default configuration without conditional or external branches.
# -G parses configuration without starting a daemon or loading host keys.
if ! command -v sshd >/dev/null; then echo -
elif ! test -r /etc/ssh/sshd_config; then echo '?'
elif ! awk 'tolower($0) ~ /^[[:space:]]*(match|include)([[:space:]=]|$)/ {exit 1}' /etc/ssh/sshd_config; then echo branch
else
 (sshd -G && echo YV_DONE) | awk '
 $1=="passwordauthentication" {p=$2;np++}
 $1=="kbdinteractiveauthentication" {k=$2;nk++}
 $1=="permitrootlogin" {r=$2;nr++}
 END {if ($0=="YV_DONE" && np==1 && nk==1 && nr==1) print p,k,r; else print "?"}'
fi
# Count records only. The 501st is a truncation sentinel.
if ! command -v journalctl >/dev/null; then echo -
else
 (journalctl -q --no-pager --since="24 hours ago" --until=now -n 501 -r -o cat -t sshd -t sshd-session && echo YV_DONE) |
 awk 'NR<=500 && /^Failed (password|publickey|keyboard-interactive[^ ]*|none|hostbased) for / {n++}
 END {if ($0=="YV_DONE" && NR>1 && NR<=502) print NR-1,n+0;else print "?"}'
fi
# Read local metadata only. No index refresh, cache writes or package locks.
if ! command -v apt >/dev/null; then echo -
else
 stamp=$(stat -c %Y /var/lib/apt/lists/*InRelease | awk '/^[0-9]+$/ {if(!s || $1<s)s=$1} END {if(s)print s;else print 0}')
 now=$(date +%s)
 (apt -o Debug::NoLocking=true -o Dir::Cache::pkgcache= -o Dir::Cache::srcpkgcache= list --upgradable && echo YV_DONE) |
 awk -v stamp="$stamp" -v now="$now" '
 /^Listing/ {list=1;next}
 $1~/^[a-z0-9.+-]+\// {n++;if ($1 ~ /-security(,|$)/) sec++;next}
 $0!="YV_DONE" {bad=1}
 END {if ($0=="YV_DONE" && (list || n>0) && !bad && now>0) print stamp,now,n+0,sec+0;else print "?"}'
fi
# Count local UID 0 records and explicit group membership entries only.
if test -r /etc/passwd && test -r /etc/group; then
 (cat /etc/passwd && echo YV_GROUP && cat /etc/group && echo YV_DONE) |
 awk -F: '$0=="YV_GROUP"{g=1;next}
 !g && NF==7 && $3~/^[0-9]+$/ {users++;if ($3==0) n++}
 g && NF==4 {groups++;if (($1=="sudo" || $1=="wheel") && $4!="") m+=split($4,a,",")}
 END {if ($0=="YV_DONE" && users && groups) print n+0,m+0;else print "?"}'
else echo '?'; fi
if command -v systemctl >/dev/null; then
 for unit in ufw.service nftables.service firewalld.service; do
  status=$(systemctl --no-pager show -p LoadState -p ActiveState "$unit") || status=
  case "$status" in
   *LoadState=not-found*) echo -;;
   *LoadState=loaded*) case "$status" in
    *ActiveState=active*) echo active;;
    *ActiveState=failed*) echo failed;;
    *ActiveState=inactive*) echo inactive;;
    *) echo '?';; esac;;
   *) echo '?';;
  esac
 done
else printf '%s\n' - - -; fi
) 2>/dev/null
