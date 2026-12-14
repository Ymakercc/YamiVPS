#!/bin/bash
# Only run in an isolated WSL mount/PID namespace, never install a service.
set -euo pipefail
[[ $$ == 1 && $EUID == 0 && $1 =~ ^[0-9]{5}$ && $1 -ge 20000 && $1 -lt 60000 ]]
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
cp /usr/bin/tmux /usr/bin/dash /usr/bin/sleep bin/
ln -s dash bin/sh
for b in /tmp/usr/sbin/sshd /usr/bin/tmux /usr/bin/dash /usr/bin/sleep; do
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
mkdir home/files/shared
printf '只读样本\n' >home/files/shared/sample.txt
# Make Unix permissions writable for this synthetic account so -R is actually tested.
chown -R 20102:20102 home/files/shared
cat >bin/query <<'END'
#!/bin/sh
set -eu
case "$SSH_ORIGINAL_COMMAND" in
    health) printf 'ok-只读\n' ;;
    session|stream)
        export PATH=/bin LC_ALL=C.UTF-8 TERM=xterm
        tmux -L lab has-session -t '=check' 2>/dev/null || exit 78
        read -r boot </proc/sys/kernel/random/boot_id
        printf '%s:' "$boot"
        # With one tmux client, choose a pane by its unique ID and recheck
        # the identity after capture. No SSH query creates a missing session.
        pane=$(tmux -L lab display-message -p -t '=check:' '#{pane_id}')
        fmt='#{pid}:#{session_id}:#{session_created}:#{pane_id}:#{@instance}'
        tmux -L lab display-message -p -t "$pane" "$fmt"
        tmux -L lab capture-pane -p -t "$pane"
        tmux -L lab display-message -p -t "$pane" "$fmt"
        if [ "$SSH_ORIGINAL_COMMAND" = stream ]; then sleep 90; fi ;;
    *) exit 77 ;;
esac
END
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
chroot /tmp /usr/sbin/sshd -t
cut -d' ' -f1,2 etc/host.pub
# Parent closes stdin to release the fixture. PID namespace reaps tmux and sshd.
chroot /tmp /usr/sbin/sshd -D -e &
server=$!
sleep .4
kill -0 "$server"
# Only the parent fixture (not the SSH account's query interface) controls lifetime.
control() {
    HOME=/home/view LC_ALL=C.UTF-8 TERM=xterm chroot --userspec=20101:20101 /tmp /bin/tmux -L lab -f /dev/null "$@"
}
create_sample() {
    control new-session -d -s check 'echo RESTORE_OK; sleep 160'
    control set-option -t check @instance "$(cat /proc/sys/kernel/random/uuid)"
}
control new-session -d -s keeper 'sleep 160'
create_sample
echo READY
while read -r -t 150 action; do
    case "$action" in
        replace) control kill-session -t '=check'; create_sample ;;
        drop) control kill-session -t '=check' ;;
        *) break ;;
    esac
    echo ACK
done
kill "$server" || true
wait "$server" || true
