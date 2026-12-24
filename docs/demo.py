#!/usr/bin/env python3
"""Records demo.gif and board.png: the real sy, with a fake Claude Code and made-up sessions.

usage: demo.py <path of sy>

Everything happens in a temporary home, with tmux servers of its own. Needs
tmux, Pillow and the DejaVu fonts. It plays three parts, told apart by its
first argument: the recorder, `cswap`, and Claude Code itself.
"""
import json
import os
import re
import select
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import termios
import time
import tty
import unicodedata

HERE = os.path.dirname(os.path.abspath(__file__))
COLUMNS, ROWS = 116, 26
ACCOUNTS = {1: ("me@example.com", "u1"), 2: ("work@example.com", "u2")}

ORANGE, DIM, GREEN, BOLD, OFF = "\x1b[38;5;173m", "\x1b[38;5;245m", "\x1b[38;5;114m", "\x1b[1m", "\x1b[0m"

# name: account, repository, branch, title, state at first, minutes in that state, conversation
LIVE = {  # repositories with distinct colors
    "webhook": (1, "shop", "retry-webhooks", "Retry webhooks", "idle", 0, []),
    "login": (2, "platform", "fix/login", "Fix login redirect", "waiting", 4, [
        ("> ", "after login I land on a 404, can you check?"),
        ("● ", "The redirect keeps the old /account path. I fixed it in auth.ts and want to run the tests."),
    ]),
    "cache": (1, "backend", "main", "Explain the cache", "idle", 95, [("> ", "how does the cache layer work?")]),
    "terraform": (2, "terraform", "eu-west", "Move staging to EU", "busy", 12, [("> ", "move staging to eu-west")]),
}
# id: account, repository, branch, title, days ago, pull request, summary, archived
PAST = {
    "ci": (2, "platform", "faster-ci", "Speed up the CI", 1, 124,
           "The CI took 14 minutes because each job ran `npm ci` again. **Dependencies are cached** and the tests run in **four shards** in `ci.yml`: it takes 5 minutes.", False),
    "docs": (1, "guide", "main", "Onboarding guide for new contributors", 3, 0,
             "Wrote `CONTRIBUTING.md`, a **guide for new contributors**, from the setup to the first pull request. The section on **deployment is still to do**.", False),
    "invoices": (1, "shop", "fix/rounding", "Fix invoice rounding", 40, 87,
                 "Totals were **off by one cent**, because `total()` rounded each line before the sum. Amounts are now **kept in cents**, with a test for each currency.", True),
    "darkmode": (2, "platform", "dark-mode", "Add a dark mode", 21, 98, "", True),
    "upgrade": (1, "shop", "node-24", "Upgrade to Node 24", 33, 91, "", True),
}

KEYWORDS = {"ci": ["GitHub Actions", "cache", "test shards", "build time"], "docs": ["onboarding", "contributors", "setup", "pull request"],
            "invoices": ["invoices", "rounding", "cents", "currency"]}
PROMPTS = {"darkmode": "follow the theme of the system, with a switch to override it", "upgrade": "move the shop to Node 24 and fix what breaks"}


def directory(account):
    """Where claude-swap keeps the configuration of an account."""
    return f".local/share/claude-swap/sessions/{account}-{ACCOUNTS[account][0]}"


# --- Claude Code -----------------------------------------------------------

def claude(account, args):
    home = os.environ["HOME"]
    if "-p" in args:  # sy summarize
        given = sys.stdin.read()
        text = next(p[6] for p in PAST.values() if p[3] in given)
        print(json.dumps({"structured_output": {"summary": text, "keywords": KEYWORDS[next(k for k, p in PAST.items() if p[3] in given)]}}))
        return
    name = args[-1]
    if name in PAST:
        _, repo, _, title, _, _, summary, _ = PAST[name]
        state, minutes = "idle", 0
        talk = [("> ", "some invoices are off by one cent"), ("● ", summary.replace("*", "").replace("`", "")), ("● ", "PR #87 is merged.")]
    else:
        _, repo, _, title, state, minutes, talk = LIVE[name]
    pid, start = os.getpid(), open("/proc/self/stat").read().rsplit(")", 1)[1].split()[19]
    since = time.time() - 60 * minutes

    def register():
        entry = {"pid": pid, "procStart": start, "sessionId": name, "cwd": os.getcwd(), "name": title, "status": state,
                 "startedAt": int(1000 * (time.time() - 60 * minutes - 600)), "statusUpdatedAt": int(1000 * since)}
        if state == "waiting":
            entry["waitingFor"] = "permission prompt"
        path = f"{home}/{directory(account)}/sessions/{pid}.json"
        with open(path + ".new", "w") as f:
            json.dump(entry, f)
        os.rename(path + ".new", path)

    typed, frame, asked = "", 0, time.time()

    def draw():
        width = os.get_terminal_size().columns
        out = ["", f" {ORANGE}▄█▀██▀█▄{OFF}  {BOLD}Claude Code{OFF}", f" {ORANGE}▀██████▀{OFF}  {DIM}Demo model{OFF}",
               f" {ORANGE} ▘▘  ▝▝ {OFF}  {DIM}~/{repo}{OFF}", ""]
        for mark, text in talk:
            color = DIM if mark == "> " else ""
            for i, line in enumerate(wrap(text, width - 6)):
                out.append(f" {color}{mark if i == 0 else '  '}{line}{OFF}")
            out.append("")
        if state == "busy":
            out += [f" {ORANGE}{'·✢✳✻✽✻✳✢'[frame // 2 % 8]} Working… {DIM}({int(time.time() - asked)}s){OFF}", ""]
        if state == "waiting":
            out += [f" {DIM}{'─' * (width - 2)}{OFF}", f" {BOLD}Bash command{OFF}", "", "   npm test -- auth", "",
                    " Do you want to proceed?", f" {ORANGE}❯ 1. Yes{OFF}", "   2. No, and tell Claude what to do differently"]
            cursor = ""
        else:
            out += [f" {DIM}{'─' * (width - 2)}{OFF}", f" ❯ {typed}", f" {DIM}{'─' * (width - 2)}{OFF}", f" {DIM}? for shortcuts{OFF}"]
            cursor = f"\x1b[{len(out) - 2};{4 + len(typed)}H\x1b[?25h"
        sys.stdout.write("\x1b[?25l\x1b[H" + "".join(line + "\x1b[K\r\n" for line in out) + "\x1b[J" + cursor)
        sys.stdout.flush()

    def change(new):
        nonlocal state, since, asked
        state, since, asked = new, time.time(), time.time()
        register()

    register()
    tty.setraw(0, termios.TCSANOW)
    sys.stdout.write("\x1b[2J")
    while True:
        draw()
        frame += 1
        if name == "login" and state == "busy" and time.time() - asked > 2.5:
            talk.append(("● ", "All 42 tests pass. The redirect works again, in every language."))
            change("idle")
        if not select.select([0], [], [], 0.1)[0]:
            continue
        for key in os.read(0, 1000).decode(errors="ignore"):
            if key == "\r" and state == "waiting":
                talk.append(("● ", "Bash(npm test -- auth)"))
                change("busy")
            elif key == "\r" and typed:
                talk.append(("> ", typed))
                typed = ""
                change("busy")
            elif key.isprintable():
                typed += key


def wrap(text, width):
    lines = [""]
    for word in text.split():
        if len(lines[-1]) + len(word) >= width:
            lines.append("")
        lines[-1] += word + " "
    return [line.rstrip() for line in lines]


# --- recorder --------------------------------------------------------------

class Stage:
    """A home with sessions, and a terminal to film."""

    def __init__(self, sy):
        self.home = tempfile.mkdtemp(prefix="sy")
        os.mkdir(self.socket(""), 0o700)
        self.sy = os.path.abspath(sy)
        self.env = {"HOME": self.home, "TMUX_TMPDIR": self.home, "XDG_RUNTIME_DIR": self.home, "LANG": "C.UTF-8",
                    "TERM": "xterm-256color", "SHELL": "/bin/sh", "PATH": f"{self.home}/bin:{os.environ['PATH']}"}
        self.frames = []  # time, screen, cursor, caption
        self.caption = ("", "")

    def socket(self, name):
        """With only a name, tmux would fall back to the servers of the user if the home had been deleted."""
        return f"{self.home}/tmux-{os.getuid()}/{name}"

    def write(self, name, content, mode=0o600):
        path = os.path.join(self.home, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            f.write(content)
        os.chmod(path, mode)

    def run(self, *args, **options):
        return subprocess.run(args, env=self.env, check=True, text=True, capture_output=True, **options).stdout

    def tmux(self, *args):
        return self.run("tmux", "-f", "/dev/null", "-S", self.socket("film"), *args)

    def prepare(self):
        me = os.path.abspath(__file__)
        self.write("bin/cswap", f'#!/bin/sh\nexec "{sys.executable}" "{me}" cswap "$@"\n', 0o700)
        self.write(".claude.json", '{"oauthAccount":{"accountUuid":"none"}}')
        self.write(".claude/settings.json", '{"cleanupPeriodDays":365}')
        self.write(".local/share/claude-swap/sequence.json",
                   json.dumps({"accounts": {str(n): {"email": e, "uuid": u} for n, (e, u) in ACCOUNTS.items()}}))
        for n, (_, uuid) in ACCOUNTS.items():
            self.write(f"{directory(n)}/.claude.json", json.dumps({"oauthAccount": {"accountUuid": uuid}}))
            self.write(f"{directory(n)}/sessions/.keep", "")
        for name, (account, repo, branch, title, days, pr, _, _) in PAST.items():
            at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - 86400 * days))
            cwd = f"{self.home}/{repo}"
            os.makedirs(cwd, exist_ok=True)
            entries = [{"type": "user", "cwd": cwd, "gitBranch": branch, "timestamp": at, "message": {"content": PROMPTS.get(name, title)}},
                       {"type": "session-owner", "accountUuid": ACCOUNTS[account][1]}, {"type": "ai-title", "aiTitle": title}]
            if pr:
                entries.append({"type": "pr-link", "prUrl": f"https://example.com/{repo}/pull/{pr}", "prNumber": pr, "prRepository": repo})
            self.write(f".claude/projects/demo/{name}.jsonl", "".join(json.dumps(e) + "\n" for e in entries))
        self.run(self.sy, "summarize", "ci", "docs", "invoices")
        with sqlite3.connect(f"{self.home}/.local/share/switch-yard/index.db") as db:
            for name, past in PAST.items():
                if past[7]:
                    db.execute("INSERT INTO kept (session_id, archived_at) VALUES (?, 1) ON CONFLICT DO UPDATE SET archived_at = 1", (name,))

        self.tmux("new-session", "-d", "-x", "80", "-y", "24", "sleep", "600")
        self.tmux("set-option", "-g", "status", "off")
        for name in ["login", "cache", "terraform", "webhook"]:  # the last one is filmed
            account, repo, branch = LIVE[name][:3]
            self.write(f"{repo}/.git/HEAD", f"ref: refs/heads/{branch}\n")
            self.pane = self.tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-x", str(COLUMNS), "-y", str(ROWS), "-c", f"{self.home}/{repo}",
                                  "--", self.sy, "-a", str(account), "--", name).strip()
            self.film(1.2, record=False)

    def film(self, seconds, record=True):
        end = time.time() + seconds
        while time.time() < end:
            began = time.time()
            if record:
                screen = self.tmux("capture-pane", "-p", "-e", "-N", "-t", self.pane)
                cursor = self.tmux("display-message", "-p", "-t", self.pane, "#{cursor_x} #{cursor_y} #{cursor_flag}").split()
                self.frames.append((began, screen, cursor, self.caption))
            time.sleep(max(0, 0.08 - (time.time() - began)))

    def press(self, *keys, caption=None, wait=1.2):
        if caption:
            self.caption = caption
            self.film(0.9)
        for key in keys:
            self.tmux("send-keys", "-t", self.pane, key)
            self.film(0.12)
        self.film(wait)

    def type(self, text, wait=0.6):
        for c in text:
            self.tmux("send-keys", "-t", self.pane, "-l", c)
            self.film(0.045)
        self.film(wait)

    def play(self):
        self.caption = ("", "You are working in a session")
        self.film(1.0)
        self.type("retry failed webhooks, with a backoff")
        self.press("Enter", wait=1.4)
        self.press("C-x", "b", caption=("C-x b", "Another one needs you: open the board"), wait=2.6)
        self.board = self.frames[-1]
        self.press("Enter", caption=("RET", "Join it"), wait=1.4)
        self.press("Enter", caption=("", "Answer, and Claude goes on"), wait=3.8)
        self.press("C-x", "b", caption=("C-x b", "Back to the board"), wait=1.2)
        self.press("C-f", caption=("C-f", "Done sessions, with their summary"), wait=5.6)
        self.press("a", caption=("a", "Archive one"), wait=2.0)
        self.press("C-s", caption=("C-s", "Search everything, even the archive"), wait=2.8)
        self.type("rounding", wait=2.6)
        self.press("Enter", caption=("RET", "Resume it, with its own account and directory"), wait=3.5)

    def close(self):
        for server in ("switch-yard", "film"):
            subprocess.run(["tmux", "-S", self.socket(server), "kill-server"], env=self.env, capture_output=True)
        time.sleep(0.5)
        shutil.rmtree(self.home, ignore_errors=True)


# --- drawing ---------------------------------------------------------------

BACKGROUND, TEXT = (24, 26, 31), (214, 217, 224)
BASIC = [(40, 42, 48), (224, 108, 117), (152, 195, 121), (229, 192, 123), (97, 175, 239), (198, 120, 221), (86, 182, 194), (200, 204, 212),
         (110, 115, 125), (240, 128, 135), (170, 215, 140), (245, 210, 140), (120, 190, 250), (215, 140, 235), (110, 205, 215), (245, 247, 250)]


def color(n):
    if n < 16:
        return BASIC[n]
    if n >= 232:
        return (8 + 10 * (n - 232),) * 3
    n -= 16
    return tuple(0 if v == 0 else 55 + 40 * v for v in (n // 36, n // 6 % 6, n % 6))


class Painter:
    def __init__(self, size):
        from PIL import ImageFont
        root = "/usr/share/fonts/truetype/dejavu/"
        self.fonts = [ImageFont.truetype(root + f, size) for f in ("DejaVuSansMono.ttf", "DejaVuSansMono-Bold.ttf")]
        self.name = ImageFont.truetype(root + "DejaVuSansMono-Bold.ttf", size + 6)
        self.sans = ImageFont.truetype(root + "DejaVuSans.ttf", size + 1)
        self.cw = round(self.fonts[0].getlength("M"))
        self.ch = round(size * 1.3)
        self.margin = size

    def cells(self, screen):
        """Yields the row, column, character and style of each character."""
        fg, bg, bold, reverse = TEXT, None, False, False
        for y, line in enumerate(screen.split("\n")[:ROWS]):
            x = 0
            for m in re.finditer(r"\x1b\[([0-9;:]*)m|\x1b[^m]*?[A-Za-z\\]|(.)", line):
                if m[2]:
                    yield y, x, m[2], (bg or BACKGROUND, fg, bold) if reverse else (fg, bg, bold)
                    x += 2 if unicodedata.east_asian_width(m[2]) in "WF" else 1
                elif m[1] is not None:
                    codes = [int(c or 0) for c in re.split("[;:]", m[1])]
                    while codes:
                        c = codes.pop(0)
                        if c == 0:
                            fg, bg, bold, reverse = TEXT, None, False, False
                        elif c == 1:
                            bold = True
                        elif c == 22:
                            bold = False
                        elif c in (7, 27):
                            reverse = c == 7
                        elif c in (38, 48):
                            kind = codes.pop(0)
                            value = color(codes.pop(0)) if kind == 5 else tuple(codes.pop(0) for _ in range(3))
                            fg, bg = (value, bg) if c == 38 else (fg, value)
                        elif c == 39:
                            fg = TEXT
                        elif c == 49:
                            bg = None
                        elif 30 <= c <= 37 or 90 <= c <= 97:
                            fg = color(c - 30 if c < 90 else c - 82)
                        elif 40 <= c <= 47 or 100 <= c <= 107:
                            bg = color(c - 40 if c < 100 else c - 92)

    def paint(self, screen, cursor, caption=None):
        from PIL import Image, ImageDraw
        cw, ch, margin = self.cw, self.ch, self.margin
        bar = 0 if caption is None else 3 * ch
        image = Image.new("RGB", (COLUMNS * cw + 2 * margin, ROWS * ch + 2 * margin + bar), BACKGROUND)
        draw = ImageDraw.Draw(image)
        for y, x, char, (fg, bg, bold) in self.cells(screen):
            left, top = margin + x * cw, margin + y * ch
            if bg:
                draw.rectangle((left, top, left + cw - 1, top + ch - 1), fill=bg)
            if char in "█┃│─┌┐└┘":  # drawn, for the lines to be continuous
                mx, my, t = left + cw // 2, top + ch // 2, 2 if char == "┃" else 1
                if char == "█":
                    draw.rectangle((left, top, left + cw - 1, top + ch - 1), fill=fg)
                if char in "┃│└┘":
                    draw.rectangle((mx, top, mx + t - 1, my), fill=fg)
                if char in "┃│┌┐":
                    draw.rectangle((mx, my, mx + t - 1, top + ch - 1), fill=fg)
                if char in "─┐┘":
                    draw.rectangle((left, my, mx, my), fill=fg)
                if char in "─┌└":
                    draw.rectangle((mx, my, left + cw - 1, my), fill=fg)
            elif char != " ":
                draw.text((left, top), char, font=self.fonts[bold], fill=fg)
        if cursor[2] == "1":
            left, top = margin + int(cursor[0]) * cw, margin + int(cursor[1]) * ch
            draw.rectangle((left, top, left + cw - 1, top + ch - 1), fill=TEXT)
        if caption is not None:
            top = image.height - bar
            draw.rectangle((0, top, image.width, image.height), fill=(217, 119, 87))
            key, text = caption
            x, middle = 2 * margin, top + bar // 2
            if key:
                w = self.fonts[1].getlength(key)
                draw.rounded_rectangle((x, middle - ch * 0.8, x + w + 2 * cw, middle + ch * 0.8), 5, fill=(255, 250, 242))
                draw.text((x + cw, middle), key, font=self.fonts[1], fill=(43, 29, 23), anchor="lm")
                x += w + 4 * cw
            draw.text((x, middle), text, font=self.sans, fill=(255, 255, 255), anchor="lm")
            draw.text((image.width - 2 * margin, middle), "switch-yard", font=self.name, fill=(43, 29, 23), anchor="rm")
        return image


def save(stage):
    painter = Painter(14)
    images, durations = [], []
    frames = stage.frames + [(stage.frames[-1][0] + 1.5,) + stage.frames[-1][1:]]
    for frame, following in zip(frames, frames[1:]):
        length = following[0] - frame[0]
        if images and frame[1:] == last:
            durations[-1] += length
            continue
        last = frame[1:]
        images.append(painter.paint(*last))
        durations.append(length)
    # One palette for all: what does not change between two frames costs nothing.
    from PIL import Image
    # The colors of sy cover few pixels: give them some weight.
    marks = [color(n) for n in (39, 214, 75, 80, 111, 114, 176, 210, 222)]
    sample = Image.new("RGB", (images[0].width, images[0].height * 6 + 40 * len(marks)))
    for i, mark in enumerate(marks):
        sample.paste(mark, (0, images[0].height * 6 + 40 * i, sample.width, images[0].height * 6 + 40 * (i + 1)))
    for i in range(6):
        sample.paste(images[i * (len(images) - 1) // 5], (0, i * images[0].height))
    palette = sample.quantize(128, dither=Image.Dither.NONE)
    images = [i.quantize(palette=palette, dither=Image.Dither.NONE) for i in images]
    images[0].save(f"{HERE}/demo.gif", save_all=True, append_images=images[1:], duration=[max(20, round(100 * d) * 10) for d in durations], loop=0, optimize=False)
    Painter(18).paint(*stage.board[1:3]).quantize(256).save(f"{HERE}/board.png", optimize=True)
    print(f"{len(images)} pictures, {sum(durations):.0f} s, {os.path.getsize(f'{HERE}/demo.gif') // 1024} KiB")


def main():
    if sys.argv[1] == "cswap":
        args = sys.argv[2:]
        if args[0] == "run":
            claude(next(n for n, (email, _) in ACCOUNTS.items() if args[1] in (str(n), email)), args[3:])
        elif args[0] == "list":
            print(json.dumps({"accounts": [{"number": n, "usage": {"fiveHour": {"pct": pct}}} for n, pct in ((1, 23), (2, 64))]}))
        return
    for s in (signal.SIGTERM, signal.SIGHUP):  # for what follows to be cleaned
        signal.signal(s, lambda *_: sys.exit(1))
    stage = Stage(sys.argv[1])
    try:
        stage.prepare()
        stage.play()
        save(stage)
    finally:
        stage.close()


if __name__ == "__main__":
    main()
