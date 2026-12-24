"""Disposable Linux only, as root. Creates and removes one account and one policy file.

Administrator mode sends a sudo password on standard input, waits for the helper's
first line and only then sends its data. This checks that exchange with the real
sudo and, if installed, with sudo-rs, which reads ahead. YAMI_SUDO adds another one.
"""
import base64
import os
import secrets
import subprocess
import sys
import unittest

NAME = "yvsudo"
RULE = "/etc/sudoers.d/yvsudo"
WORD = "密 码'\"$x"
KINDS = [p for p in ("/usr/bin/sudo", "/usr/lib/cargo/bin/sudo", os.environ.get("YAMI_SUDO", "")) if os.path.exists(p)]
COPY = ["/usr/bin/python3", "-I", "-S", "-B", "-c", "import os;os.write(1,b\"YV+\\n\")\nimport sys;sys.stdout.buffer.write(b'%d ' % os.geteuid() + sys.stdin.buffer.read())"]


def run(sudo, flags, data):
    return subprocess.run([sudo, *flags, "-k", "-u", "root", "--", *COPY], input=data, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, timeout=30, user=NAME, group=NAME, extra_groups=[], cwd="/")


def ask(sudo, data):
    p = subprocess.Popen([sudo, "-S", "-k", "-u", "root", "--", *COPY], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                         stderr=subprocess.PIPE, user=NAME, group=NAME, extra_groups=[], cwd="/")
    p.stdin.write(WORD.encode() + b"\n")
    p.stdin.flush()
    first = p.stdout.readline()
    out, err = p.communicate(data, timeout=30)
    return p.returncode, first + out, err


def policy(line):
    with open(RULE, "w") as f:
        f.write(line + "\n")
    os.chmod(RULE, 0o440)


class SudoInput(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        subprocess.run(["useradd", "--system", "--user-group", "--shell", "/bin/sh", NAME], check=True)
        cls.addClassCleanup(lambda: (os.path.exists(RULE) and os.unlink(RULE), subprocess.run(["userdel", NAME], check=True)))
        subprocess.run(["chpasswd"], input=("%s:%s\n" % (NAME, WORD)).encode(), check=True)
        policy(NAME + " ALL=(ALL:ALL) ALL")

    def test_data_after_the_first_line(self):
        data = b'{"Op":"x"}\n' + base64.b64encode(secrets.token_bytes(300000)) + b"\n\0\xff end"
        for sudo in KINDS:
            with self.subTest(sudo):
                code, out, err = ask(sudo, data)
                self.assertEqual(code, 0, err)
                self.assertTrue(out == b"YV+\n0 " + data, (len(out), len(data), out[:80]))
                self.assertNotIn(WORD.encode(), err)

    def test_wrong_password_ends_with_the_input(self):
        for sudo in KINDS:
            with self.subTest(sudo):
                r = run(sudo, ["-S"], b"wrong\n")
                self.assertNotEqual(r.returncode, 0)
                self.assertEqual(r.stdout, b"")

    def test_without_a_password_nothing_is_read(self):
        for sudo in KINDS:
            with self.subTest(sudo):
                r = run(sudo, ["-n"], WORD.encode() + b"\n")
                self.assertNotEqual(r.returncode, 0)
                self.assertEqual(r.stdout, b"")
        policy(NAME + " ALL=(ALL:ALL) NOPASSWD: ALL")
        self.addCleanup(policy, NAME + " ALL=(ALL:ALL) ALL")
        for sudo in KINDS:
            with self.subTest(sudo + " open"):
                self.assertEqual(run(sudo, ["-n"], b"data").stdout, b"YV+\n0 data")


if __name__ == "__main__":
    if os.geteuid() != 0 or not KINDS:
        sys.exit("needs root and sudo on a disposable system")
    unittest.main()
