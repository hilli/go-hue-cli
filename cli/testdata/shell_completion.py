"""Exercise real Readline/ZLE Tab completion without executing device commands."""

import fcntl
import json
import os
import pty
import re
import select
import shlex
import signal
import struct
import sys
import termios
import time

shell, executable, directory, helper = sys.argv[1:]
quote = shlex.quote
initialization = "PS1='HUE_READY> '\nHISTFILE=/dev/null\n"
if shell == "bash":
    initialization += f"source {quote(helper)}\n"
    initialization += """bind -x '"\\C-x\\C-p":printf "\\nHUE_BUFFER:%s:HUE_END\\n" "$READLINE_LINE"; READLINE_LINE=""'\n"""
else:
    initialization += """autoload -Uz compinit
compinit -D -i
_hue_capture() { print -r -- "HUE_BUFFER:$BUFFER:HUE_END"; BUFFER=""; zle reset-prompt; }
zle -N _hue_capture
bindkey '^X^P' _hue_capture
"""
initialization += f"source {quote(os.path.join(directory, 'completion'))}\n"
rc = os.path.join(directory, ".zshrc" if shell == "zsh" else "bashrc")
with open(rc, "w") as file:
    file.write(initialization)

# bash-completion 2.12+ moved _get_comp_words_by_ref, which Cobra uses, into a
# compat file loaded from bash_completion.d. Load only that file, not other
# installed completions.
compat_dir = os.path.join(directory, "compat")
os.mkdir(compat_dir)
helper_dir = os.path.dirname(os.path.abspath(helper))
for candidate in (
    "/etc/bash_completion.d",
    helper_dir.removesuffix("/share/bash-completion") + "/etc/bash_completion.d",
    os.path.join(helper_dir, "bash_completion.d"),
):
    compat = os.path.join(candidate, "000_bash_completion_compat.bash")
    if os.path.isfile(compat):
        os.symlink(compat, os.path.join(compat_dir, os.path.basename(compat)))
        break

pid, terminal = pty.fork()
if pid == 0:
    os.environ["TERM"] = "xterm-256color"
    os.environ["ZDOTDIR"] = directory
    os.environ["BASH_COMPLETION_USER_FILE"] = "/dev/null"
    os.environ["BASH_COMPLETION_USER_DIR"] = os.path.join(directory, "no-user-data")
    os.environ["BASH_COMPLETION_COMPAT_DIR"] = compat_dir
    os.environ["XDG_DATA_DIRS"] = os.path.join(directory, "no-data")
    args = ["-d", "-i"] if shell == "zsh" else ["--noprofile", "--rcfile", rc, "-i"]
    os.execv(executable, [executable] + args)

fcntl.ioctl(terminal, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 160, 0, 0))


def read_until(marker):
    output = b""
    deadline = time.monotonic() + 10
    while marker not in output:
        remaining = deadline - time.monotonic()
        if remaining <= 0 or not select.select([terminal], [], [], remaining)[0]:
            raise AssertionError(f"shell timed out: {output!r}")
        chunk = os.read(terminal, 65536)
        if not chunk:
            raise AssertionError(f"shell exited: {output!r}")
        output += chunk
    return output.decode("utf-8", errors="replace")


try:
    read_until(b"HUE_READY> ")
    cases = [
        ("hue-cli lights get entre\\ sk", "entre skohylde"),
        ("hue-cli lights get bad", "bad dør"),
        ("hue-cli lights get bad\\ d", "bad dør"),
        ("hue-cli lights get stue/de", "stue/desk"),
        ("hue-cli scenes get stue/rea", "stue/read"),
        ("hue-cli scenes get rea", "read"),
        ("hue-cli scenes get KØKKEN/re", "KØKKEN/relax"),
    ]
    for command, expected in cases:
        # Tab runs the generated completion script; the key binding captures the
        # resulting edit buffer, then clears it. Enter is never sent.
        os.write(terminal, (command + "\t\x18\x10").encode())
        output = read_until(b":HUE_END")
        match = re.search(r"HUE_BUFFER:(.*?):HUE_END", output)
        assert match, output
        words = shlex.split(match[1])
        assert words == shlex.split(command)[:-1] + [expected], (command, words, output)
        print(f"{shell}: {json.dumps(command, ensure_ascii=False)} -> {expected}")
finally:
    os.close(terminal)
    os.kill(pid, signal.SIGKILL)
    os.waitpid(pid, 0)
