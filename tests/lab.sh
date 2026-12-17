#!/bin/bash
# Only run in an isolated WSL mount/PID namespace, never install a service.
set -euo pipefail
[[ $$ == 1 && $EUID == 0 && $1 =~ ^[0-9]{5}$ && $1 -ge 20000 && $1 -lt 60000 ]]
base=$(cd "$(dirname "$0")" && pwd)
port=$1
deb=$2
[[ $(stat -Lc %i /proc/self/ns/mnt) != "$3" ]]
mount --make-rprivate /
mount -t tmpfs -o size=96M,mode=0755 tmpfs /tmp
cd /tmp
mkdir -p usr/sbin bin dev etc/ssh run/sshd srv tmp lib/x86_64-linux-gnu lib64 home/{view,files} proc
chmod 1777 tmp
mkdir -p dev/pts usr/lib/locale lib/terminfo
mount -t devpts devpts dev/pts -o newinstance,ptmxmode=0666,mode=0620
ln -s pts/ptmx dev/ptmx
cp -a /usr/lib/locale/C.utf8 usr/lib/locale/
cp -a /usr/share/terminfo/. lib/terminfo/
for n in null zero random urandom; do
    touch dev/$n
    mount --bind /dev/$n dev/$n
done
mount -t proc -o nosuid,nodev,noexec proc proc
sshd="$deb/usr/sbin/sshd"
cp "$sshd" usr/sbin/
cp "$deb/usr/lib/x86_64-linux-gnu/libwrap.so.0.7.6" lib/x86_64-linux-gnu/libwrap.so.0
echo '95b291d957f87dd200796c4986c97b6f4d970e26ad620ec9174e69c13ec5c137  usr/sbin/sshd' | sha256sum -c --status
echo 'bf170759385436eaa60892f5422fb16412f7b449b2875a42b6c6a7ad5239791a  lib/x86_64-linux-gnu/libwrap.so.0' | sha256sum -c --status
tools=(/usr/bin/{tmux,dash,sleep,awk,uname,cat,cut,df,free,id,getconf})
cp -L "${tools[@]}" bin/
ln -s dash bin/sh
for b in /tmp/usr/sbin/sshd "${tools[@]}"; do
    ldd "$b" | awk '/=> \// {print $3} /^\s*\/lib/ {print $1}' | while read -r so; do cp -L --parents "$so" .; done
done
cp -L /lib64/ld-linux-x86-64.so.2 lib64/
cat >etc/passwd <<'END'
root:*:0:0:root:/:/bin/sh
sshd:*:110:110:sshd:/run/sshd:/bin/sh
view:x:20101:20101:viewer:/home/view:/bin/sh
files:x:20102:20102:files:/home/files:/bin/sh
END
printf 'root:x:0:\nsshd:x:110:\nview:x:20101:\nfiles:x:20102:\n' >etc/group
printf 'passwd: files\ngroup: files\nhosts: files\n' >etc/nsswitch.conf
printf '127.0.0.1 localhost\n' >etc/hosts
# Separate keys and accounts, all credentials exist in RAM only.
for name in view files; do
    read -r pub
    [[ $pub =~ ^ssh-ed25519\ [A-Za-z0-9+/=]+$ ]]
    printf 'restrict %s\n' "$pub" >etc/$name.pub
done
if [[ ${4:-} == m1 ]]; then
    mkdir -p home/demo home/writer/YamiVPS
    # Fault injection fills only this disposable 2 MiB mount inside the test namespace.
    mount -t tmpfs -o size=2M,nosuid,nodev,noexec tmpfs home/writer/YamiVPS
    echo 'writer:x:20104:20104:fixture:/home/writer:/bin/sh' >>etc/passwd
    echo 'writer:x:20104:' >>etc/group
    printf 'original\n' >home/writer/YamiVPS/sample.txt
    ln -s /etc/passwd home/writer/YamiVPS/link.txt
    chmod 750 home/writer home/writer/YamiVPS
    chown -R 20104:20104 home/writer
    echo 'demo:x:20103:20103:fixture:/home/demo:/bin/sh' >>etc/passwd
    echo 'demo:x:20103:' >>etc/group
    read -r pub
    [[ $pub =~ ^ssh-ed25519\ [A-Za-z0-9+/=]+$ ]]
    printf 'restrict,pty %s\n' "$pub" >etc/demo.pub
    read -r pub
    [[ $pub =~ ^ssh-ed25519\ [A-Za-z0-9+/=]+$ ]]
    printf 'restrict %s\n' "$pub" >etc/writer.pub
    cat >bin/echo-only <<'END'
#!/bin/sh
# A fixed service simulator. The fixture never evaluates client-provided shell text.
case "${SSH_ORIGINAL_COMMAND:-}" in
    *'systemctl --no-pager show --property=Id,LoadState,ActiveState,SubState,InvocationID,ActiveEnterTimestampMonotonic,UnitFileState -- demo.service')
        n=1
        if [ -f /tmp/newid ]; then read -r n </tmp/newid; fi
        printf 'Id=demo.service\nLoadState=loaded\nActiveState=active\nSubState=running\nInvocationID=%s\nActiveEnterTimestampMonotonic=1\nUnitFileState=enabled\n' "$n"
        exit 0 ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; systemctl --no-ask-password restart -- demo.service')
        if [ -f /tmp/newid ]; then printf '3\n' >/tmp/newid; exit 255; fi
        printf '2\n' >/tmp/newid; exit 0 ;;
    *'docker --host unix:///var/run/docker.sock container inspect --format '*" 1111111111111111111111111111111111111111111111111111111111111111")
        state=running
        if [ -f /tmp/container-state ]; then read -r state </tmp/container-state; fi
        printf '1111111111111111111111111111111111111111111111111111111111111111|/api-demo|%s|2026-12-14T01:00:00Z|zero|none\n' "$state"
        exit 0 ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; docker --host unix:///var/run/docker.sock container stop 1111111111111111111111111111111111111111111111111111111111111111')
        printf 'exited\n' >/tmp/container-state
        exit 0 ;;
    '') ;;
    *) exit 77 ;;
esac
printf 'READY_PTY\n'
count=0
invalid=0
while IFS= read -r line; do
    case "$line" in
        '验收') printf '已收到中文\n' ;;
        'BATCH-END')
            printf 'CHECKED_%d_ERRORS_%d\n' "$count" "$invalid"
            count=0
            invalid=0 ;;
        *)
            count=$((count+1))
            if [ "$line" != "row-$count-中文-Alpha09" ]; then invalid=$((invalid+1)); fi ;;
    esac
done
END
    chmod 755 bin/echo-only
fi
mkdir home/files/shared
printf '只读样本\n' >home/files/shared/sample.txt
# Make Unix permissions writable for this synthetic account so -R is actually tested.
chown -R 20102:20102 home/files/shared
cat >bin/query <<'END'
#!/bin/sh
set -eu
export PATH=/bin
case "$SSH_ORIGINAL_COMMAND" in
    'export LC_ALL=C SYSTEMD_COLORS=0; printf YV-PONG') printf YV-PONG ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; systemctl --no-pager show --property=Id,LoadState,ActiveState,NRestarts -- demo.service '*)
        # Fixed synthetic reply. Never evaluate commands sent by the test client.
        printf 'demo.service|failed|1\n' ;;
    '# YV2 opt-in:'*)
        [ "$SSH_ORIGINAL_COMMAND" = "$(cat /bin/monitor2.sh)" ] || exit 77
        . /bin/monitor2.sh ;;
    'export LC_ALL=C;'*)
        [ "$SSH_ORIGINAL_COMMAND" = "$(cat /bin/monitor.sh)" ] || exit 77
        sleep() {
            if [ -e /tmp/pause ]; then /bin/sleep 25; fi
            /bin/sleep "$1"
        }
        . /bin/monitor.sh ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; ('*)
        [ "$SSH_ORIGINAL_COMMAND" = "export LC_ALL=C SYSTEMD_COLORS=0; $(cat /bin/inspection.sh)" ] || exit 77
        # Fixed synthetic sources in the disposable chroot.
        journalctl() { printf '%s\n' 'Failed password for synthetic-only' 'Accepted publickey for synthetic-only'; }
        apt() { printf '%s\n' 'Listing...' 'pkg/test-security 1.0 amd64'; }
        stat() { echo 1700000000; }
        date() { echo 1700000100; }
        systemctl() { printf '%s\n' 'LoadState=loaded' 'ActiveState=failed'; }
        . /bin/inspection.sh ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; # One bounded,'*)
        [ "$SSH_ORIGINAL_COMMAND" = "export LC_ALL=C SYSTEMD_COLORS=0; $(cat /bin/memory.sh)" ] || exit 77
        # Synthetic journal only. Check that messages and unrelated entries never leave the fixture.
        journalctl() {
            printf '%s\n' '1700000001.000010 host kernel: Out of memory: Killed process 155 (private-data)' \
                          '1700000002.000000 host kernel: another entry' \
                          '1700000003.000000 host kernel: Memory cgroup out of memory: Killed process 812 (private-data)'
        }
        . /bin/memory.sh ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; set -eu'*)
        [ "$SSH_ORIGINAL_COMMAND" = "export LC_ALL=C SYSTEMD_COLORS=0; $(cat /bin/tmux.sh)" ] || exit 77
        exec /bin/sh /bin/tmux.sh ;;
    'export LC_ALL=C SYSTEMD_COLORS=0; free -h; cat /proc/swaps') free -h; cat /proc/swaps ;;
    health) printf 'ok-只读\n' ;;
    session|stream)
        export PATH=/bin LC_ALL=C.UTF-8 TERM=xterm
        tmux has-session -t '=yamivps' 2>/dev/null || exit 78
        read -r boot </proc/sys/kernel/random/boot_id
        printf '%s:' "$boot"
        # With one tmux client, choose a pane by its unique ID and recheck
        # the identity after capture. No SSH query creates a missing session.
        pane=$(tmux display-message -p -t '=yamivps:' '#{pane_id}')
        fmt='#{pid}:#{session_id}:#{session_created}:#{pane_id}:#{@instance}'
        tmux display-message -p -t "$pane" "$fmt"
        tmux capture-pane -p -t "$pane"
        tmux display-message -p -t "$pane" "$fmt"
        if [ "$SSH_ORIGINAL_COMMAND" = stream ]; then sleep 90; fi ;;
    *) exit 77 ;;
esac
END
if [[ ${4:-} == m1 ]]; then
    cp "$base"/../cmd/yamivps/scripts/{monitor,monitor2,tmux,memory,inspection}.sh bin/
fi
chmod 755 bin/query
ssh-keygen -q -t ed25519 -N '' -f etc/host
cat >etc/ssh/sshd_config <<END
ListenAddress 127.0.0.1
Port $port
PidFile /run/lab.pid
HostKey /etc/host
AuthorizedKeysFile /etc/%u.pub
AuthenticationMethods publickey
PermitRootLogin no
AllowUsers view files
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
PermitTTY no
DisableForwarding yes
PermitUserRC no
Subsystem sftp internal-sftp
Match User view
    ForceCommand /bin/query
Match User files
    ChrootDirectory /home/files
    ForceCommand internal-sftp -R -d /shared
END
if [[ ${4:-} == m1 ]]; then
    sed -i 's/^AllowUsers view files$/AllowUsers view files demo writer/' etc/ssh/sshd_config
    cat >>etc/ssh/sshd_config <<'END'
Match User demo
    PermitTTY yes
    ForceCommand /bin/echo-only
Match User writer
    ForceCommand internal-sftp -d /home/writer -u 0077
END
fi
chroot /tmp /usr/sbin/sshd -t
cut -d' ' -f1,2 etc/host.pub
# Parent closes stdin to release the fixture. PID namespace reaps tmux and sshd.
chroot /tmp /usr/sbin/sshd -D -e &
server=$!
sleep .4
kill -0 "$server"
# Only the parent fixture (not the SSH account's query interface) controls lifetime.
control() {
    HOME=/home/view LC_ALL=C.UTF-8 TERM=xterm chroot --userspec=20101:20101 /tmp /bin/tmux -f /dev/null "$@"
}
create_sample() {
    control new-session -d -s yamivps 'echo RESTORE_OK; sleep 160'
    control set-option -t yamivps @instance "$(cat /proc/sys/kernel/random/uuid)"
}
control new-session -d -s keeper 'sleep 160'
create_sample
echo READY
limit=150
if [[ ${5:-} == endurance ]]; then limit=87600; fi
while read -r -t "$limit" action; do
    case "$action" in
        pause) touch tmp/pause ;;
        resume) rm -f tmp/pause ;;
        replace) control kill-session -t '=yamivps'; create_sample ;;
        drop) control kill-session -t '=yamivps' ;;
        *) break ;;
    esac
    echo ACK
done
kill "$server" || true
wait "$server" || true
